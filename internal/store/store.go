package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/owner"
	"qunguan/internal/repeat"
)

type State struct {
	ReviewDay        string                           `json:"review_day,omitempty"`
	ReviewKinds      map[string]int64                 `json:"review_kinds,omitempty"`
	Policy           model.PlatformPolicy             `json:"platform_policy,omitzero"`
	Security         owner.Security                   `json:"owner_security,omitzero"`
	Activities       map[int64]model.GroupActivities  `json:"activities,omitempty"`
	SpamHistory      map[int64]*model.SpamHistory     `json:"spam_history,omitempty"`
	MessageDeletions map[string]model.MessageDeletion `json:"message_deletions,omitempty"`
	NightLocks       map[int64]model.NightLock        `json:"night_locks,omitempty"`
	Statistics       map[int64]*model.ChatStatistics  `json:"statistics,omitempty"`
	Chats            map[int64]*model.Chat            `json:"chats"`
	Admins           map[string]*model.Admin          `json:"admins"`
	Settings         map[int64]*model.Settings        `json:"settings"`
	TurnstileConfig  model.TurnstileConfig            `json:"turnstile_config,omitzero"`
	TurnstileSecrets map[int64]string                 `json:"turnstile_secrets,omitempty"`
	Sessions         map[string]*model.WebSession     `json:"sessions"`
	Verify           map[string]*model.Verification   `json:"verify"`
	Mutes            map[string]model.MuteLock        `json:"mutes,omitempty"`
	Users            map[int64]*model.User            `json:"users"`
	Panels           map[int64]*model.Panel           `json:"panels"`
	Audits           []model.Audit                    `json:"audits"`
	Logs             []model.ModLog                   `json:"logs"`
	Seq              int64                            `json:"seq"`
	OwnerCreds       *owner.Credentials               `json:"owner_credentials,omitempty"`
	BotTokenState    *owner.TokenState                `json:"bot_token_state,omitempty"`
	ActivationState  *owner.ActivationState           `json:"activation_state,omitempty"`
	GlobalDefaults   *model.GlobalDefaults            `json:"global_defaults,omitempty"`
	JEVConfig        *model.JEVConfig                 `json:"jev_config,omitempty"`
	ModelConfigs     map[string]model.ModelConfig     `json:"model_configs,omitempty"`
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
	if st.SpamHistory == nil {
		st.SpamHistory = map[int64]*model.SpamHistory{}
	}
	if st.MessageDeletions == nil {
		st.MessageDeletions = map[string]model.MessageDeletion{}
	}
	if st.NightLocks == nil {
		st.NightLocks = map[int64]model.NightLock{}
	}
	if st.Statistics == nil {
		st.Statistics = map[int64]*model.ChatStatistics{}
	}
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
	if st.TurnstileSecrets == nil {
		st.TurnstileSecrets = map[int64]string{}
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
	if st.ModelConfigs == nil {
		st.ModelConfigs = map[string]model.ModelConfig{}
	}
}

type Store struct {
	Repeats *repeat.History
	path    string
	mu      sync.Mutex
	st      *State
}

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("empty data file")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	s := &Store{path: path, st: newState(), Repeats: repeat.New(path + ".repeat.sqlite")}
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
	for id, sealed := range s.st.TurnstileSecrets {
		if settings := s.st.Settings[id]; settings != nil {
			settings.TurnstileSealed = sealed
		}
	}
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
		_ = os.Remove(tmp)
		return err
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
	s.mu.Lock()
	defer s.mu.Unlock()
	key := adminKey(chatID, userID)
	prev, had := s.st.Mutes[key]
	if lock.AppliedUntil == 0 && !lock.Permanent {
		delete(s.st.Mutes, key)
	} else {
		s.st.Mutes[key] = lock
	}
	if err := s.persist(); err != nil {
		if had {
			s.st.Mutes[key] = prev
		} else {
			delete(s.st.Mutes, key)
		}
		return err
	}
	return nil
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
		if st.Policy.PauseJoins && (c.IsGroup() || c.IsChannel()) && (!ok || prev.Removed && !c.Removed) {
			return ErrIntakePaused
		}
		if ok && cp.Title == "" {
			cp.Title = prev.Title
		}
		st.Chats[c.ID] = &cp
		if _, ok := st.Settings[c.ID]; !ok {
			// First time this chat joins - apply global defaults if configured
			def := model.DefaultSettings(c.ID)
			if gd := st.GlobalDefaults; gd != nil && c.IsGroup() {
				// Deep copy global defaults to this chat
				def.TemplateRevision = gd.Revision
				def.AdminApproval = gd.AdminApproval
				def.RevivalEnabled = gd.RevivalEnabled && c.Type == "supergroup"
				def.SpeechChecks.ReminderDeleteSec = gd.ReminderSeconds
				if gd.SpamFilter {
					def.AntiSpam.Filters["link"] = true
				}
				def.WelcomeEnabled = gd.WelcomeEnabled
				def.WelcomeText = gd.WelcomeText
				def.VerifyEnabled = gd.VerifyEnabled
				def.VerifyType = gd.VerifyType
				if gd.VerifyEntrySec > 0 {
					def.VerifyEntrySec = gd.VerifyEntrySec
				}
				def.VerifyTimeoutSec = gd.VerifyTimeoutSec
				def.VerifyFailAction = gd.VerifyFailAction
				def.QAQuestion = gd.QAQuestion
				def.QAAnswers = append([]string(nil), gd.QAAnswers...)
				def.KeywordEnabled = gd.KeywordEnabled
				def.Keywords = append([]string(nil), gd.Keywords...)
				def.AdEnabled = gd.AdEnabled
				if gd.RateLimit.WindowSeconds > 0 {
					def.RateLimit = gd.RateLimit
				}
				def.NicknameEnabled = gd.NicknameEnabled
				def.BioEnabled = gd.BioEnabled
				def.MessageCheckEnabled = gd.MessageCheckEnabled
				def.SpeechChecks.SpeechContent = gd.SpeechChecks
				def.ProfileReview = gd.ProfileReview
				def.RequireAvatar = gd.RequireAvatar
				def.RequireUsername = gd.RequireUsername
				def.ModerationRules = append([]model.ModerationRule{}, gd.ModerationRules...)
				def.Penalties = model.ClonePenalties(gd.Penalties)
				// Only supergroups can have join requests; elsewhere the switch stays off.
				if c.Type == "supergroup" {
					def.JoinRequestScreening = gd.JoinRequestScreening
				}
			}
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
	if in.AntiRepeat.Mode == "" {
		in.AntiRepeat = model.DefaultAntiRepeat()
	}
	in.RevivalGames = append([]string(nil), in.RevivalGames...)
	in.WelcomeButtons = append([]model.WelcomeButton(nil), in.WelcomeButtons...)
	in.Whitelist = append([]int64(nil), in.Whitelist...)
	if in.VerifyEntrySec <= 0 {
		in.VerifyEntrySec = 60
	}
	if in.RateLimit.WindowSeconds == 0 {
		in.RateLimit = model.DefaultRateLimit()
	}
	// 旧群没有此字段，显式保存的 0 则表示永久，两者需分开处理。
	restriction := model.NewMemberRestriction{Minutes: 1}
	if in.NewMemberRestriction != nil {
		restriction = *in.NewMemberRestriction
	}
	in.NewMemberRestriction = &restriction
	if in.AntiSpam.Action == "" {
		in.AntiSpam = model.DefaultAntiSpam()
	}
	in.AntiSpam.Filters = maps.Clone(in.AntiSpam.Filters)
	if in.AntiSpam.Filters == nil {
		in.AntiSpam.Filters = map[string]bool{}
	}
	if _, ok := in.AntiSpam.Filters[model.SpamFilterInlineBot]; !ok {
		in.AntiSpam.Filters[model.SpamFilterInlineBot] = true
	}
	in.AntiSpam.Allow = append([]int64{}, in.AntiSpam.Allow...)
	in.SpeechChecks.NicknameWords = append([]string(nil), in.SpeechChecks.NicknameWords...)
	if in.NightMode.Mode == "" {
		in.NightMode = model.DefaultNightMode()
	}
	in.QAAnswers = append([]string(nil), in.QAAnswers...)
	in.Keywords = append([]string(nil), in.Keywords...)
	if in.ModerationRules != nil {
		in.ModerationRules = append([]model.ModerationRule{}, in.ModerationRules...)
	}
	in.Penalties = model.ClonePenalties(in.Penalties)
	return in
}

// UpdateSettings applies fn to the current settings of one chat while holding the
// store lock, so concurrent writers (Telegram panel, Web PUT) cannot overwrite
// each other's changes. When fn returns an error nothing is stored.
func (s *Store) UpdateSettings(chatID int64, fn func(*model.Settings) error) (model.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateSettingsLocked(chatID, fn)
}

// 在同一把锁内校验预览时的来源和目标版本，避免预览后覆盖其他管理员的修改。
func (s *Store) CopySettings(sourceID, chatID int64, sourceVersion, targetVersion time.Time, fn func(*model.Settings) error) (model.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sourceID == chatID {
		return model.Settings{}, ErrCloneChanged
	}
	for id, version := range map[int64]time.Time{sourceID: sourceVersion, chatID: targetVersion} {
		chat := s.st.Chats[id]
		current := s.st.Settings[id]
		if chat == nil || !chat.IsGroup() || chat.Removed || current == nil && !version.IsZero() || current != nil && !current.UpdatedAt.Equal(version) {
			return model.Settings{}, ErrCloneChanged
		}
	}
	return s.updateSettingsLocked(chatID, fn)
}

var ErrCloneChanged = errors.New("预览后群设置有变化")

func (s *Store) updateSettingsLocked(chatID int64, fn func(*model.Settings) error) (model.Settings, error) {
	prev, had := s.st.Settings[chatID]
	var cur model.Settings
	if had {
		cur = cloneSettings(*prev)
	} else {
		cur = model.DefaultSettings(chatID)
	}
	if err := fn(&cur); err != nil {
		return cloneSettings(cur), err
	}
	cur.ChatID = chatID
	cur.UpdatedAt = time.Now().UTC()
	next := cloneSettings(cur)
	s.st.Settings[chatID] = &next
	// 关闭统计后会漏掉进退群事件，早于这次中断的在群状态不能再用来推算留存。
	stats := s.st.Statistics[chatID]
	var lastPause int64
	if stats != nil {
		lastPause = stats.LastPause
		if had && prev.StatisticsEnabled && !next.StatisticsEnabled {
			stats.LastPause = cur.UpdatedAt.Unix()
		}
	}
	if err := s.persist(); err != nil {
		if stats != nil {
			stats.LastPause = lastPause
		}
		if had {
			s.st.Settings[chatID] = prev
		} else {
			delete(s.st.Settings, chatID)
		}
		return cloneSettings(cur), err
	}
	return cloneSettings(cur), nil
}

func (s *Store) PutSettings(stng model.Settings) error {
	_, err := s.UpdateSettings(stng.ChatID, func(current *model.Settings) error {
		*current = stng
		return nil
	})
	return err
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
		switch kind {
		case "join_request", "rule_match", "nickname", "bio", "ad", "mute_decision", "keyword", "rate_limit", "spam", "message":
			day := time.Now().Format("2006-01-02")
			if day != st.ReviewDay || st.ReviewKinds == nil {
				st.ReviewDay = day
				st.ReviewKinds = make(map[string]int64)
			}
			st.ReviewKinds[kind]++
		}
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
		if v.Status == "pending" && v.Type == "turnstile" && st.turnstileConfig(v.ChatID).Rejected {
			cp.RecheckAt = time.Now().UTC()
		}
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
func (s *Store) WrongVerify(expected model.Verification) (model.Verification, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.st.Verify[expected.ID]
	if !ok || !SameVerification(*v, expected) || v.Status != "pending" || v.RecoveryBlocked || !v.RecheckAt.IsZero() || !time.Now().Before(v.ExpiresAt) {
		return model.Verification{}, false, false
	}
	next := *v
	next.Attempts++
	failed := next.MaxAttempts > 0 && next.Attempts >= next.MaxAttempts
	if failed {
		next.Status = "failed"
	}
	if err := s.persistVerificationLocked(v, next); err != nil {
		return model.Verification{}, false, false
	}
	return *v, failed, true
}

// 认领与截止时间检查在同一把存储锁内完成，答题和超时只能有一方成功。
func (s *Store) ClaimVerify(expected model.Verification, next string) (model.Verification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.st.Verify[expected.ID]
	if !ok || !SameVerification(*v, expected) || v.Status != "pending" || v.RecoveryBlocked || !v.RecheckAt.IsZero() {
		return model.Verification{}, false
	}
	expired := !time.Now().Before(v.ExpiresAt)
	if expired != (next == "timeout") {
		return model.Verification{}, false
	}
	if v.Type == "turnstile" && (s.st.Settings[v.ChatID] == nil || s.st.turnstileConfig(v.ChatID).Rejected) {
		return model.Verification{}, false
	}
	claimed := *v
	claimed.Status = next
	if err := s.persistVerificationLocked(v, claimed); err != nil {
		return model.Verification{}, false
	}
	return *v, true
}

// 首次失败持久化计时起点，后续只在内存中推迟复查，避免反复写入整份状态。
func (s *Store) DelayVerifyRestore(expected model.Verification, now time.Time) (model.Verification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.st.Verify[expected.ID]
	if v == nil || v.Status != "passed_waiting_restore" || v.RecoveryBlocked || !SameVerification(*v, expected) {
		return model.Verification{}, ErrVerificationChanged
	}
	previous := v.RecheckAt
	v.RecheckAt = now.Add(15 * time.Second)
	if v.RestoreFailedAt.IsZero() {
		v.RestoreFailedAt = now
		if err := s.persist(); err != nil {
			v.RecheckAt = previous
			v.RestoreFailedAt = time.Time{}
			return model.Verification{}, err
		}
	}
	return *v, nil
}

func (s *Store) DueVerifications(now time.Time) []model.Verification {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Verification
	for _, v := range s.st.Verify {
		if v.Status != "pending" && v.Status != "passed_waiting_restore" {
			continue
		}
		switch {
		case v.RecoveryBlocked:
			out = append(out, *v)
		case !v.RecheckAt.IsZero():
			if !v.RecheckAt.After(now) {
				// 已通过的记录只在恢复失败时退避，扫描不能改动管理员正在操作的快照。
				if v.Status == "pending" {
					v.RecheckAt = now.Add(15 * time.Second)
				}
				out = append(out, *v)
			}
		case v.Status == "passed_waiting_restore" && (v.PriorUntil <= now.Unix() || v.PriorUntil-now.Unix() >= 40):
			out = append(out, *v)
		case v.Status == "pending" && !v.ExpiresAt.After(now):
			out = append(out, *v)
		}
	}
	return out
}

func clonePanel(p model.Panel) model.Panel {
	if p.RuleDraft != nil {
		d := *p.RuleDraft
		p.RuleDraft = &d
	}
	if p.RuleOrig != nil {
		o := *p.RuleOrig
		p.RuleOrig = &o
	}
	return p
}

func (s *Store) PutPanel(p model.Panel) error {
	return s.Update(func(st *State) error {
		cp := clonePanel(p)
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
	return clonePanel(*p), true
}

// UpdatePanelAndSettings checks and changes one user's panel and one chat's
// settings in a single store lock and a single write. panelFn runs first; when
// either function returns an error nothing is stored. A wizard commit uses it so
// that "the draft is still valid" and "the rules are written" cannot be split by
// a deadline or another writer.
func (s *Store) UpdatePanelAndSettings(userID, chatID int64, panelFn func(*model.Panel) error, settingsFn func(*model.Settings) error) (model.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prevPanel, hadPanel := s.st.Panels[userID]
	var p model.Panel
	if hadPanel {
		p = clonePanel(*prevPanel)
	}
	p.PrivateChatID = userID
	prevSet, hadSet := s.st.Settings[chatID]
	cur := model.DefaultSettings(chatID)
	if hadSet {
		cur = cloneSettings(*prevSet)
	}
	if err := panelFn(&p); err != nil {
		return cloneSettings(cur), err
	}
	if err := settingsFn(&cur); err != nil {
		return cloneSettings(cur), err
	}
	cur.ChatID = chatID
	cur.UpdatedAt = time.Now().UTC()
	np, ns := clonePanel(p), cloneSettings(cur)
	s.st.Panels[userID], s.st.Settings[chatID] = &np, &ns
	if err := s.persist(); err != nil {
		if hadPanel {
			s.st.Panels[userID] = prevPanel
		} else {
			delete(s.st.Panels, userID)
		}
		if hadSet {
			s.st.Settings[chatID] = prevSet
		} else {
			delete(s.st.Settings, chatID)
		}
		return cloneSettings(cur), err
	}
	return cloneSettings(cur), nil
}

// UpdatePanel runs fn on a copy of the user's panel under the store lock and
// stores the result when fn returns nil. Check-and-change steps use it so two
// clicks of the same button cannot both pass the check.
func (s *Store) UpdatePanel(userID int64, fn func(*model.Panel) error) error {
	return s.Update(func(st *State) error {
		var cur model.Panel
		if p, ok := st.Panels[userID]; ok {
			cur = clonePanel(*p)
		}
		cur.PrivateChatID = userID
		if err := fn(&cur); err != nil {
			return err
		}
		cur.PrivateChatID = userID
		st.Panels[userID] = &cur
		return nil
	})
}

func (s *Store) OwnerCredentials() *owner.Credentials {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.OwnerCreds == nil {
		return nil
	}
	cp := *s.st.OwnerCreds
	return &cp
}

func (s *Store) PutOwnerCredentials(creds *owner.Credentials) error {
	return s.Update(func(st *State) error {
		if creds == nil {
			st.OwnerCreds = nil
		} else {
			cp := *creds
			st.OwnerCreds = &cp
		}
		return nil
	})
}

func (s *Store) BotTokenState() *owner.TokenState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.BotTokenState == nil {
		return nil
	}
	cp := *s.st.BotTokenState
	return &cp
}

func (s *Store) PutBotTokenState(state *owner.TokenState) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	previous := s.st.BotTokenState
	if state == nil {
		s.st.BotTokenState = nil
	} else {
		cp := *state
		s.st.BotTokenState = &cp
	}
	if err := s.persist(); err != nil {
		s.st.BotTokenState = previous
		return err
	}
	return nil
}

// ActivationState retrieves the current activation state
func (s *Store) ActivationState() *owner.ActivationState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.ActivationState == nil {
		return nil
	}
	cp := *s.st.ActivationState
	return &cp
}

// PutActivationState persists the activation state atomically
func (s *Store) PutActivationState(state *owner.ActivationState) error {
	return s.Update(func(st *State) error {
		if state == nil {
			st.ActivationState = nil
		} else {
			cp := *state
			st.ActivationState = &cp
		}
		return nil
	})
}

// GlobalDefaults retrieves global default rules
func (s *Store) GlobalDefaults() *model.GlobalDefaults {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.GlobalDefaults == nil {
		return nil
	}
	cp := *s.st.GlobalDefaults
	cp.QAAnswers = append([]string(nil), cp.QAAnswers...)
	cp.Keywords = append([]string(nil), cp.Keywords...)
	cp.ModerationRules = append([]model.ModerationRule{}, cp.ModerationRules...)
	cp.Penalties = model.ClonePenalties(cp.Penalties)
	return &cp
}

func cloneGlobalDefaults(in model.GlobalDefaults) model.GlobalDefaults {
	in.QAAnswers = append([]string(nil), in.QAAnswers...)
	in.Keywords = append([]string(nil), in.Keywords...)
	in.ModerationRules = append([]model.ModerationRule{}, in.ModerationRules...)
	in.Penalties = model.ClonePenalties(in.Penalties)
	return in
}

// UpdateGlobalDefaults runs fn on the saved defaults (an empty value when none
// are saved) while holding the store lock and stores what fn returns. When fn
// returns an error nothing is stored, so a check inside fn and the write
// cannot be separated by another writer.
func (s *Store) UpdateGlobalDefaults(fn func(cur model.GlobalDefaults) (model.GlobalDefaults, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.st.GlobalDefaults
	cur := model.GlobalDefaults{}
	if prev != nil {
		cur = *prev
	}
	next, err := fn(cloneGlobalDefaults(cur))
	if err != nil {
		return err
	}
	cp := cloneGlobalDefaults(next)
	s.st.GlobalDefaults = &cp
	if err := s.persist(); err != nil {
		s.st.GlobalDefaults = prev
		return err
	}
	return nil
}

// PutGlobalDefaults persists global default rules atomically
func (s *Store) PutGlobalDefaults(defaults *model.GlobalDefaults) error {
	return s.Update(func(st *State) error {
		if defaults == nil {
			st.GlobalDefaults = nil
		} else {
			cp := *defaults
			cp.QAAnswers = append([]string(nil), cp.QAAnswers...)
			cp.Keywords = append([]string(nil), cp.Keywords...)
			cp.ModerationRules = append([]model.ModerationRule{}, cp.ModerationRules...)
			st.GlobalDefaults = &cp
		}
		return nil
	})
}

// JEVConfig retrieves JEV configuration
func (s *Store) JEVConfig() *model.JEVConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.JEVConfig == nil {
		return nil
	}
	cp := *s.st.JEVConfig
	return &cp
}

// PutJEVConfig persists JEV configuration atomically
func (s *Store) PutJEVConfig(jev *model.JEVConfig) error {
	return s.Update(func(st *State) error {
		if jev == nil {
			st.JEVConfig = nil
		} else {
			cp := *jev
			st.JEVConfig = &cp
		}
		return nil
	})
}

// ModelConfigs 返回模型能力配置的副本。
func (s *Store) ModelConfigs() map[string]model.ModelConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneModelConfigs(s.st.ModelConfigs)
}

// PutModelConfigs 原子保存模型能力配置。
func (s *Store) PutModelConfigs(configs map[string]model.ModelConfig) error {
	return s.Update(func(st *State) error {
		st.ModelConfigs = cloneModelConfigs(configs)
		return nil
	})
}

func cloneModelConfigs(in map[string]model.ModelConfig) map[string]model.ModelConfig {
	if in == nil {
		return map[string]model.ModelConfig{}
	}
	out := make(map[string]model.ModelConfig, len(in))
	for id, cfg := range in {
		out[id] = cfg
	}
	return out
}
