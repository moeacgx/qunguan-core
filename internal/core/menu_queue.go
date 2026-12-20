package core

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// 只在一次私聊操作内复用成员查询结果，权限条件仍按每个入口重新判断。
type menuKey struct{}
type menuAction struct {
	user          int64
	access        map[int64]Access
	target        int64
	version       time.Time
	renderVersion *time.Time
	saved, failed bool
}

func actionOf(ctx context.Context) *menuAction {
	a, _ := ctx.Value(menuKey{}).(*menuAction)
	return a
}

func checkMenuWrite(ctx context.Context, id int64, st *model.Settings) error {
	if ctx.Err() != nil {
		return bad("处理超时，请重试")
	}
	if a := actionOf(ctx); a != nil && a.target != 0 && (a.target != id || !a.version.Equal(st.UpdatedAt)) {
		return bad("设置已变更，请用 /start 重新打开")
	}
	return nil
}

type menuPage struct {
	mid     int
	chat    int64
	version time.Time
	buttons map[string]string
}

// 使用短随机标识，避免长规则和活动按钮超过 Telegram 的 64 字节限制。
func (s *Service) prepareMenu(ctx context.Context, user, chat int64, kb *tg.InlineKeyboard) *menuPage {
	if actionOf(ctx) == nil || kb == nil {
		return nil
	}
	p := &menuPage{chat: chat, buttons: map[string]string{}}
	if a := actionOf(ctx); a.renderVersion != nil {
		p.version = *a.renderVersion
		a.renderVersion = nil
	} else if chat != 0 {
		p.version = s.store.Settings(chat).UpdatedAt
	}
	for _, row := range kb.InlineKeyboard {
		for i, b := range row {
			if b.CallbackData == "" {
				continue
			}
			token := "p:" + rand.Text()
			p.buttons[token] = b.CallbackData
			row[i].CallbackData = token
		}
	}
	return p
}

func (s *Service) publishMenu(user int64, mid int, p *menuPage) {
	if p != nil {
		p.mid = mid
		s.pages.Store(user, p)
	}
}

func (s *Service) runMenu(ctx context.Context, u tg.Update, user int64, queued *menuPage) {
	lock := &s.menuLocks[uint64(user)%uint64(len(s.menuLocks))]
	lock.Lock()
	defer lock.Unlock()
	if ctx.Err() != nil {
		return
	}
	work, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	a := &menuAction{user: user, access: map[int64]Access{}}
	work = context.WithValue(work, menuKey{}, a)
	var err error
	if q := u.CallbackQuery; q != nil {
		panel, ok := s.store.Panel(user)
		raw, _ := s.pages.Load(user)
		page, _ := raw.(*menuPage)
		// 仅允许入队时有效的同群导航跟随前一次重绘，写操作必须匹配当前页。
		if queued != nil && page != nil && queued.mid == page.mid && queued.chat == page.chat {
			data := queued.buttons[q.Data]
			if strings.HasPrefix(data, "nav:") || strings.HasPrefix(data, "home:") || data == "list" || data == "groups" || data == "home" {
				page = queued
			}
		}
		if !ok || page == nil || page.mid != q.Message.MessageID || panel.MessageID != page.mid || panel.PrivateChatID != user || panel.SelectedChat != page.chat || page.buttons[q.Data] == "" {
			err = bad("按钮已过期，请用 /start 重新打开")
		} else {
			a.target, a.version = page.chat, page.version
			copyQuery := *q
			copyQuery.Data = page.buttons[q.Data]
			err = s.dispatchCallback(work, &copyQuery)
		}
	} else {
		s.HandleUpdate(work, u)
	}
	if ctx.Err() != nil || (err == nil && !a.failed && work.Err() == nil) {
		return
	}
	text := "处理失败，请重新打开菜单核对设置"
	var op *OpError
	switch {
	case a.saved:
		text = "设置已保存，请重新打开 /start"
	case work.Err() != nil:
		text = "处理超时，请重新打开 /start 核对设置"
	case errors.As(err, &op):
		text = op.Msg
	case a.failed:
		text = "菜单刷新失败，请重新打开 /start"
	default:
		slog.Warn("私聊操作失败", "user", user, "err", err)
	}
	s.menuNotice(ctx, user, text)
}

func (s *Service) menuNotice(ctx context.Context, user int64, text string) {
	send, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if _, err := s.tg.SendMessage(send, user, esc(text), nil); err != nil {
		slog.Warn("私聊反馈失败", "user", user, "err", err)
	}
}

// 轮询实例独占队列。固定分片保证同一用户顺序执行，停止时等待所有任务退出。
type menuClick struct {
	user  int64
	token string
}
type menuJob struct {
	update tg.Update
	page   *menuPage
}
type menuQueue struct {
	lanes   [16]chan menuJob
	pending sync.Map
	cleanAt time.Time
	seen    map[string]time.Time
	wg      sync.WaitGroup
}

func (s *Service) newMenuQueue(ctx context.Context) *menuQueue {
	m := &menuQueue{seen: map[string]time.Time{}}
	for i := range m.lanes {
		lane := make(chan menuJob, 16)
		m.lanes[i] = lane
		m.wg.Go(func() {
			for ctx.Err() == nil {
				select {
				case <-ctx.Done():
					return
				case job := <-lane:
					u := job.update
					if q := u.CallbackQuery; q != nil {
						s.runMenu(ctx, u, q.From.ID, job.page)
						m.pending.Delete(menuClick{q.From.ID, q.Data})
					} else {
						s.runMenu(ctx, u, u.Message.Chat.ID, nil)
					}
				}
			}
		})
	}
	return m
}

func (m *menuQueue) offer(ctx context.Context, s *Service, u tg.Update) bool {
	q := u.CallbackQuery
	if q == nil {
		if u.Message == nil || u.Message.Chat.Type != "private" {
			return false
		}
		id := u.Message.Chat.ID
		select {
		case m.lanes[uint64(id)%16] <- menuJob{update: u}:
		default:
			m.wg.Go(func() { s.menuNotice(ctx, id, "操作繁忙，请稍后重试") })
		}
		return true
	}
	if strings.HasPrefix(q.Data, "vf:") {
		return false
	}
	now := time.Now()
	if _, ok := m.seen[q.ID]; ok {
		return true
	}
	if now.After(m.cleanAt) {
		m.cleanAt = now.Add(time.Minute)
		for id, t := range m.seen {
			if now.Sub(t) > time.Minute {
				delete(m.seen, id)
			}
		}
	}
	m.seen[q.ID] = now
	var text string
	id := q.From.ID
	switch {
	case id <= 0 || q.Message == nil || q.Message.Chat.Type != "private" || q.Message.Chat.ID != id || q.Message.MessageID <= 0 || q.Message.Date <= 0 || !strings.HasPrefix(q.Data, "p:") || len(q.Data) > 64:
		text = "按钮已失效，请用 /start 重新打开"
	default:
		raw, _ := s.pages.Load(id)
		page, _ := raw.(*menuPage)
		if _, busy := m.pending.LoadOrStore(menuClick{id, q.Data}, true); !busy {
			select {
			case m.lanes[uint64(id)%16] <- menuJob{update: u, page: page}:
			default:
				m.pending.Delete(menuClick{q.From.ID, q.Data})
				text = "操作繁忙，请稍后重试"
			}
		}
	}
	m.wg.Go(func() {
		ack, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := s.tg.AnswerCallbackQuery(ack, q.ID, text, text != ""); err != nil {
			slog.Warn("按钮回执失败", "id", q.ID, "err", err)
		}
	})
	return true
}
