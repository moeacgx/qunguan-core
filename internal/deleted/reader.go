// Package deleted 通过机器人的只读 MTProto 连接核对注销标记。
package deleted

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
)

const pageSize = 100

// Reader 仅复用内存会话，换 Bot 时清空。关闭更新订阅，避免启动第二个消息接收器。
type Reader struct {
	appID    int
	appHash  string
	mu       sync.Mutex
	identity [32]byte
	storage  *session.StorageMemory
}

func New(appID int, appHash string) *Reader {
	if appID <= 0 || appHash == "" {
		return nil
	}
	return &Reader{appID: appID, appHash: appHash}
}

var ErrBusy = errors.New("正在核对成员，请稍后重试")
var errUnavailable = errors.New("无法核对成员状态")

func (r *Reader) query(ctx context.Context, token string, botID int64, run func(context.Context, *tg.Client) error) error {
	if token == "" || botID <= 0 {
		return errUnavailable
	}
	if !r.mu.TryLock() {
		return ErrBusy
	}
	defer r.mu.Unlock()
	key := sha256.Sum256([]byte(token))
	if r.storage == nil || key != r.identity {
		r.identity = key
		r.storage = &session.StorageMemory{}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := telegram.NewClient(r.appID, r.appHash, telegram.Options{NoUpdates: true, SessionStorage: r.storage})
	err := client.Run(ctx, func(ctx context.Context) error {
		status, err := client.Auth().Status(ctx)
		if err != nil {
			return err
		}
		if !status.Authorized {
			if _, err := client.Auth().Bot(ctx, token); err != nil {
				return err
			}
		}
		self, err := client.Self(ctx)
		if err != nil || self == nil || !self.Bot || self.ID != botID {
			return errUnavailable
		}
		return run(ctx, client.API())
	})
	// 上层只得到固定错误文案，避免透传连接或认证信息。
	if err != nil {
		return errUnavailable
	}
	return nil
}

type Page struct {
	Scanned int     `json:"scanned"`
	Unknown int     `json:"unknown"`
	Next    int     `json:"next"`
	IDs     []int64 `json:"ids"`
}

func deletedUser(u *tg.User) bool {
	return u != nil && u.ID > 0 && u.Deleted && !u.Bot && !u.Self
}

func (r *Reader) Scan(ctx context.Context, token string, botID, chatID int64, kind string, offset int) (Page, error) {
	page := Page{IDs: []int64{}}
	err := r.query(ctx, token, botID, func(ctx context.Context, api *tg.Client) error {
		var users []tg.UserClass
		regular := make(map[int64]bool)
		switch kind {
		case "group":
			if chatID >= 0 || chatID <= -1000000000000 || offset != 0 {
				return errUnavailable
			}
			result, err := api.MessagesGetFullChat(ctx, -chatID)
			if err != nil {
				return err
			}
			full, ok := result.FullChat.(*tg.ChatFull)
			if !ok || full.ID != -chatID {
				return errUnavailable
			}
			members, ok := full.Participants.(*tg.ChatParticipants)
			if !ok || members.ChatID != -chatID {
				return errUnavailable
			}
			users = result.Users
			page.Scanned = len(members.Participants)
			for _, p := range members.Participants {
				if member, ok := p.(*tg.ChatParticipant); ok {
					regular[member.UserID] = true
				}
			}
		case "supergroup":
			if chatID > -1000000000001 || chatID < -1997852516352 {
				return errUnavailable
			}
			// 机器人只有 Bot API 对话 ID 时使用零 access_hash。
			result, err := api.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{
				Channel: &tg.InputChannel{ChannelID: -chatID - 1000000000000},
				Filter:  &tg.ChannelParticipantsRecent{}, Offset: offset, Limit: pageSize,
			})
			if err != nil {
				return err
			}
			members, ok := result.(*tg.ChannelsChannelParticipants)
			if !ok {
				return errUnavailable
			}
			users = members.Users
			page.Scanned = len(members.Participants)
			if page.Scanned > 0 && offset+page.Scanned < members.Count {
				page.Next = offset + page.Scanned
			}
			for _, p := range members.Participants {
				if member, ok := p.(*tg.ChannelParticipant); ok {
					regular[member.UserID] = true
				}
			}
		default:
			return errUnavailable
		}
		for _, raw := range users {
			u, ok := raw.(*tg.User)
			if !ok || !regular[u.ID] {
				continue
			}
			delete(regular, u.ID)
			if deletedUser(u) && u.ID != botID {
				page.IDs = append(page.IDs, u.ID)
			}
		}
		page.Unknown = len(regular)
		return nil
	})
	return page, err
}

func (r *Reader) Confirm(ctx context.Context, token string, botID, target int64) (bool, error) {
	confirmed := false
	err := r.query(ctx, token, botID, func(ctx context.Context, api *tg.Client) error {
		users, err := api.UsersGetUsers(ctx, []tg.InputUserClass{&tg.InputUser{UserID: target}})
		if err != nil {
			return err
		}
		if len(users) != 1 {
			return errUnavailable
		}
		u, ok := users[0].(*tg.User)
		confirmed = ok && deletedUser(u) && u.ID == target
		return nil
	})
	return confirmed, err
}
