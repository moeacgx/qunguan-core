package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"qunguan/internal/model"
)

type State struct {
	Chats    map[int64]*model.Chat          `json:"chats"`
	Admins   map[string]*model.Admin        `json:"admins"`
	Settings map[int64]*model.Settings      `json:"settings"`
	Sessions map[string]*model.WebSession   `json:"sessions"`
	Verify   map[string]*model.Verification `json:"verify"`
	Mutes    map[string]model.MuteLock      `json:"mutes,omitempty"`
	Users    map[int64]*model.User          `json:"users"`
	Panels   map[int64]*model.Panel         `json:"panels"`
	Audits   []model.Audit                  `json:"audits"`
	Logs     []model.ModLog                 `json:"logs"`
	Seq      int64                          `json:"seq"`
}

func newState() *State {
	return &State{
		Chats:    map[int64]*model.Chat{},
		Admins:   map[string]*model.Admin{},
		Settings: map[int64]*model.Settings{},
		Sessions: map[string]*model.WebSession{},
		Verify:   map[string]*model.Verification{},
		Users:    map[int64]*model.User{},
		Panels:   map[int64]*model.Panel{},
	}
}

func (st *State) normalize() {
	if st.Mutes == nil {
		st.Mutes = map[string]model.MuteLock{}
	}
	if st.Chats == nil {
		st.Chats = map[int64]*model.Chat{}
	}
	if st.Admins == nil {
		st.Admins = map[string]*model.Admin{}
	}
	if st.Settings == nil {
		st.Settings = map[int64]*model.Settings{}
	}
	if st.Sessions == nil {
		st.Sessions = map[string]*model.WebSession{}
	}
	if st.Verify == nil {
		st.Verify = map[string]*model.Verification{}
	}
	if st.Users == nil {
		st.Users = map[int64]*model.User{}
	}
	if st.Panels == nil {
		st.Panels = map[int64]*model.Panel{}
	}
	if st.Audits == nil {
		st.Audits = []model.Audit{}
	}
	if st.Logs == nil {
		st.Logs = []model.ModLog{}
	}
}

type Store struct {
	path string
	mu   sync.Mutex
	st   *State
}

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("empty data file")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	s := &Store{path: path, st: newState()}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := s.persist(); err != nil {
				return nil, err
			}
			return s, nil
		}
		return nil, err
	}
	if len(b) == 0 {
		return s, s.persist()
	}
	if err := json.Unmarshal(b, s.st); err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	s.st.normalize()
	return s, nil
}

func (s *Store) persist() error {
	s.st.normalize()
	b, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(s.path)
		if err2 := os.Rename(tmp, s.path); err2 != nil {
			return err2
		}
	}
	return nil
}

func adminKey(chatID, userID int64) string {
	return fmt.Sprintf("%d:%d", chatID, userID)
}

func (s *Store) Update(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(s.st); err != nil {
		return err
	}
	return s.persist()
}

func (s *Store) MuteLock(chatID, userID int64) (lock model.MuteLock, ok bool) {
	s.View(func(st *State) { lock, ok = st.Mutes[adminKey(chatID, userID)] })
	return
}

func (s *Store) SetMuteLock(chatID, userID int64, lock model.MuteLock) error {
	return s.Update(func(st *State) error {
		key := adminKey(chatID, userID)
		if lock.AppliedUntil == 0 {
			delete(st.Mutes, key)
		} else {
			st.Mutes[key] = lock
		}
		return nil
	})
}

func (s *Store) View(fn func(*State)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.st)
}

func (s *Store) PutUser(u model.User) {
	if u.ID == 0 {
		return
	}
	_ = s.Update(func(st *State) error {
		cp := u
		st.Users[u.ID] = &cp
		return nil
	})
}

func (s *Store) User(id int64) (model.User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.st.Users[id]
	if !ok {
		return model.User{}, false
	}
	return *u, true
}

func (s *Store) UpsertChat(c model.Chat) error {
	return s.Update(func(st *State) error {
		cp := c
		cp.UpdatedAt = time.Now().UTC()
		prev, ok := st.Chats[c.ID]
		if ok && cp.Title == "" {
			cp.Title = prev.Title
		}
		st.Chats[c.ID] = &cp
		if _, ok := st.Settings[c.ID]; !ok {
			def := model.DefaultSettings(c.ID)
			st.Settings[c.ID] = &def
		}
		return nil
	})
}

func (s *Store) Chat(id int64) (model.Chat, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.st.Chats[id]
	if !ok {
		return model.Chat{}, false
	}
	return *c, true
}

func (s *Store) Chats() []model.Chat {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.Chat, 0, len(s.st.Chats))
	for _, c := range s.st.Chats {
		out = append(out, *c)
	}
	return out
}

func (s *Store) PutAdmin(a model.Admin) error {
	return s.Update(func(st *State) error {
		cp := a
		cp.UpdatedAt = time.Now().UTC()
		st.Admins[adminKey(a.ChatID, a.UserID)] = &cp
		return nil
	})
}

func (s *Store) AdminsByChat(chatID int64) []model.Admin {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Admin
	for _, a := range s.st.Admins {
		if a.ChatID == chatID {
			out = append(out, *a)
		}
	}
	return out
}

func (s *Store) Admin(chatID, userID int64) (model.Admin, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.st.Admins[adminKey(chatID, userID)]
	if !ok {
		return model.Admin{}, false
	}
	return *a, true
}

func (s *Store) Settings(chatID int64) model.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.st.Settings[chatID]; ok {
		return cloneSettings(*st)
	}
	return model.DefaultSettings(chatID)
}

func cloneSettings(in model.Settings) model.Settings {
	in.QAAnswers = append([]string(nil), in.QAAnswers...)
	in.Keywords = append([]string(nil), in.Keywords...)
	return in
}

func (s *Store) PutSettings(stng model.Settings) error {
	return s.Update(func(st *State) error {
		cp := cloneSettings(stng)
		cp.UpdatedAt = time.Now().UTC()
		st.Settings[cp.ChatID] = &cp
		return nil
	})
}

func (s *Store) AddAudit(chatID, userID int64, kind, detail string) error {
	return s.Update(func(st *State) error {
		st.Seq++
		st.Audits = append(st.Audits, model.Audit{
			ID: st.Seq, ChatID: chatID, UserID: userID, Kind: kind, Detail: detail, At: time.Now().UTC(),
		})
		if len(st.Audits) > 500 {
			st.Audits = st.Audits[len(st.Audits)-500:]
		}
		return nil
	})
}

func (s *Store) Audits(chatID int64, limit int) []model.Audit {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 50
	}
	var out []model.Audit
	for i := len(s.st.Audits) - 1; i >= 0 && len(out) < limit; i-- {
		if s.st.Audits[i].ChatID == chatID {
			out = append(out, s.st.Audits[i])
		}
	}
	return out
}

func (s *Store) AddLog(chatID, userID int64, kind, outcome, detail string) error {
	return s.Update(func(st *State) error {
		st.Seq++
		st.Logs = append(st.Logs, model.ModLog{
			ID: st.Seq, ChatID: chatID, UserID: userID, Kind: kind, Outcome: outcome, Detail: detail, At: time.Now().UTC(),
		})
		if len(st.Logs) > 500 {
			st.Logs = st.Logs[len(st.Logs)-500:]
		}
		return nil
	})
}

func (s *Store) Logs(chatID int64, limit int) []model.ModLog {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 50
	}
	var out []model.ModLog
	for i := len(s.st.Logs) - 1; i >= 0 && len(out) < limit; i-- {
		if s.st.Logs[i].ChatID == chatID {
			out = append(out, s.st.Logs[i])
		}
	}
	return out
}

func (s *Store) PutSession(sess model.WebSession) error {
	return s.Update(func(st *State) error {
		cp := sess
		st.Sessions[sess.Token] = &cp
		return nil
	})
}

func (s *Store) Session(token string) (model.WebSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.st.Sessions[token]
	if !ok {
		return model.WebSession{}, false
	}
	return *sess, true
}

func (s *Store) DeleteSession(token string) error {
	return s.Update(func(st *State) error {
		delete(st.Sessions, token)
		return nil
	})
}

func (s *Store) PutVerify(v model.Verification) error {
	return s.Update(func(st *State) error {
		cp := v
		st.Verify[v.ID] = &cp
		return nil
	})
}

func (s *Store) Verify(id string) (model.Verification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.st.Verify[id]
	if !ok {
		return model.Verification{}, false
	}
	return *v, true
}

func (s *Store) PendingVerify(chatID, userID int64) (model.Verification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.st.Verify {
		if v.ChatID == chatID && v.UserID == userID && v.Status == "pending" {
			return *v, true
		}
	}
	return model.Verification{}, false
}

// WrongVerify records a wrong answer. failed is true when attempts are exhausted
// and the session is no longer pending.
func (s *Store) WrongVerify(id string) (model.Verification, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.st.Verify[id]
	if !ok || v.Status != "pending" {
		return model.Verification{}, false, false
	}
	v.Attempts++
	failed := v.MaxAttempts > 0 && v.Attempts >= v.MaxAttempts
	if failed {
		v.Status = "failed"
	}
	if err := s.persist(); err != nil {
		v.Attempts--
		if failed {
			v.Status = "pending"
		}
		return model.Verification{}, false, false
	}
	return *v, failed, true
}

// ClaimVerify moves a pending session to next status. False if it was not pending.
func (s *Store) ClaimVerify(id, next string) (model.Verification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.st.Verify[id]
	if !ok || v.Status != "pending" {
		return model.Verification{}, false
	}
	v.Status = next
	if err := s.persist(); err != nil {
		v.Status = "pending"
		return model.Verification{}, false
	}
	return *v, true
}

func (s *Store) DueVerifications(now time.Time) []model.Verification {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Verification
	for _, v := range s.st.Verify {
		if v.Status == "pending" && !v.ExpiresAt.After(now) {
			out = append(out, *v)
		}
	}
	return out
}

func (s *Store) PutPanel(p model.Panel) error {
	return s.Update(func(st *State) error {
		cp := p
		st.Panels[p.PrivateChatID] = &cp
		return nil
	})
}

func (s *Store) Panel(userID int64) (model.Panel, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.st.Panels[userID]
	if !ok {
		return model.Panel{}, false
	}
	return *p, true
}
