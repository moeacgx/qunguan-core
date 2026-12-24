package core

import (
	"context"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const (
	memberMessageTTL     = 48 * time.Hour
	memberMessageCap     = 100
	memberMessageMaxKeys = 2000
)

type memberMessageKey struct {
	chatID int64
	userID int64
}

type trackedMemberMessage struct {
	id int
	at time.Time
}

// trackMemberMessage 轻量记录群内普通成员近期消息，供禁言后批量删除。
func (s *Service) trackMemberMessage(m *tg.Message) {
	if m == nil || m.Chat.ID == 0 || !model.IsGroupType(m.Chat.Type) || m.MessageID <= 0 ||
		m.From == nil || m.From.ID <= 0 || m.From.IsBot || m.SenderChat != nil ||
		m.AutomaticForward || len(m.NewChatMembers) > 0 {
		return
	}
	now := time.Now()
	key := memberMessageKey{chatID: m.Chat.ID, userID: m.From.ID}

	s.memberMsgMu.Lock()
	defer s.memberMsgMu.Unlock()
	if s.memberMsgs == nil {
		s.memberMsgs = map[memberMessageKey][]trackedMemberMessage{}
	}
	kept := s.memberMsgs[key][:0]
	for _, item := range s.memberMsgs[key] {
		if now.Sub(item.at) <= memberMessageTTL {
			kept = append(kept, item)
		}
	}
	duplicate := false
	for _, item := range kept {
		if item.id == m.MessageID {
			duplicate = true
			break
		}
	}
	if !duplicate {
		kept = append(kept, trackedMemberMessage{id: m.MessageID, at: now})
	}
	if len(kept) > memberMessageCap {
		copy(kept, kept[len(kept)-memberMessageCap:])
		kept = kept[:memberMessageCap]
	}
	s.memberMsgs[key] = kept

	if len(s.memberMsgs) > memberMessageMaxKeys && now.Sub(s.memberMsgPruned) >= 5*time.Minute {
		s.memberMsgPruned = now
		for k, list := range s.memberMsgs {
			alive := list[:0]
			for _, item := range list {
				if now.Sub(item.at) <= memberMessageTTL {
					alive = append(alive, item)
				}
			}
			if len(alive) == 0 {
				delete(s.memberMsgs, k)
			} else {
				s.memberMsgs[k] = alive
			}
		}
	}
}

// takeMemberMessageIDs 取出并删除该成员已记录的消息 ID，同时合并调用方给出的消息 ID。
func (s *Service) takeMemberMessageIDs(chatID, userID int64, extra ...int) []int {
	now := time.Now()
	key := memberMessageKey{chatID: chatID, userID: userID}
	s.memberMsgMu.Lock()
	list := s.memberMsgs[key]
	delete(s.memberMsgs, key)
	s.memberMsgMu.Unlock()

	seen := map[int]bool{}
	var ids []int
	for _, item := range list {
		if now.Sub(item.at) <= memberMessageTTL && item.id > 0 && !seen[item.id] {
			seen[item.id] = true
			ids = append(ids, item.id)
		}
	}
	for _, id := range extra {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return ids
}

func (s *Service) purgeMemberMessages(ctx context.Context, chatID, userID int64, canDelete bool, extra ...int) {
	ids := s.takeMemberMessageIDs(chatID, userID, extra...)
	if !canDelete || len(ids) == 0 {
		return
	}
	if len(ids) == 1 {
		_ = s.tg.DeleteMessage(ctx, chatID, ids[0])
		return
	}
	for len(ids) > 0 {
		n := min(len(ids), memberMessageCap)
		chunk := ids[:n]
		ids = ids[n:]
		if batch, ok := s.tg.(tg.BatchDeleteAPI); ok {
			if err := batch.DeleteMessages(ctx, chatID, chunk); err == nil {
				continue
			}
		}
		for _, id := range chunk {
			_ = s.tg.DeleteMessage(ctx, chatID, id)
		}
	}
}
