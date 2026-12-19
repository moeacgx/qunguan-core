package core

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/store"
)

// 同一个管理员在两个入口继续同一份草稿。每次选择都换版本，旧按钮无法提交旧名单。
type cloneOwner struct{ bot, actor, source int64 }
type cloneDraft struct {
	mu            sync.Mutex
	expires       time.Time // 由 Service.cloneMu 保护
	sourceVersion time.Time
	view          CloneView
}

type CloneCommand struct {
	Action   string `json:"action"`
	Revision string `json:"revision,omitempty"`
	Key      string `json:"key,omitempty"`
	Target   int64  `json:"target,omitempty"`
}

type cloneField struct {
	cloneOption
	Value    string `json:"value"`
	Selected bool   `json:"selected"`
}

type cloneChange struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Reason   string `json:"reason,omitempty"`
	Selected bool   `json:"selected"`
}

type cloneTarget struct {
	ID       int64         `json:"id"`
	Title    string        `json:"title"`
	Kind     string        `json:"kind"`
	Allowed  bool          `json:"allowed"`
	Selected bool          `json:"selected"`
	Changes  []cloneChange `json:"changes,omitempty"`
	Reason   string        `json:"reason,omitempty"`
	Applied  int           `json:"applied,omitempty"`
	version  time.Time
}

type CloneView struct {
	Revision string        `json:"revision"`
	Stage    string        `json:"stage"`
	Title    string        `json:"title"`
	Fields   []cloneField  `json:"fields"`
	Targets  []cloneTarget `json:"targets"`
	Replace  bool          `json:"replace"`
	Search   string        `json:"search"`

	aiAvailable bool
}

func (v CloneView) snapshot() CloneView {
	v.Fields = slices.Clone(v.Fields)
	v.Targets = slices.Clone(v.Targets)
	for i := range v.Targets {
		v.Targets[i].Changes = slices.Clone(v.Targets[i].Changes)
	}
	return v
}

func (s *Service) draftFor(owner cloneOwner) *cloneDraft {
	s.cloneMu.Lock()
	defer s.cloneMu.Unlock()
	if s.cloneDrafts == nil {
		s.cloneDrafts = make(map[cloneOwner]*cloneDraft)
	}
	now := time.Now()
	for key, d := range s.cloneDrafts {
		if !now.Before(d.expires) && d.mu.TryLock() {
			delete(s.cloneDrafts, key)
			d.mu.Unlock()
		}
	}
	d := s.cloneDrafts[owner]
	if d == nil {
		d = &cloneDraft{}
		s.cloneDrafts[owner] = d
	}
	d.expires = now.Add(15 * time.Minute)
	return d
}

func (s *Service) cloneAccess(ctx context.Context, actor, id int64) (Access, error) {
	acc, err := s.Access(ctx, actor, id, "settings")
	if err != nil || !acc.Chat.IsGroup() || acc.ReadOnly || acc.Member.User.ID != actor || acc.Bot.User.ID != s.botIdentity().ID {
		return Access{}, denied("无法确认本群配置权限")
	}
	return acc, nil
}

func cloneTitle(chat model.Chat) string {
	title := strings.Join(strings.Fields(chat.Title), " ")
	if title == "" {
		return itoa(chat.ID)
	}
	return title
}

func cloneDisplay(st model.Settings, available bool) model.Settings {
	if !available {
		st = groupSettings(st, false)
		st.NicknameDirectOnly, st.BioDirectOnly = true, true
		st.JoinRequestScreening.NicknameDirectOnly, st.JoinRequestScreening.BioDirectOnly = true, true
	}
	return st
}

func newCloneView(chat model.Chat, source model.Settings, available bool) CloneView {
	v := CloneView{aiAvailable: available, Title: cloneTitle(chat), Stage: "fields", Targets: []cloneTarget{}}
	for _, option := range cloneOptions {
		if !available && validRuleChoice(option.Key, "ads", "keyword", "words") {
			continue
		}
		checked := option.Key == "mode" || option.Key == "duration" || option.Key == "games"
		v.Fields = append(v.Fields, cloneField{cloneOption: option, Value: cloneValue(source, option.Key), Selected: checked})
	}
	return v
}

func (v *CloneView) fieldCount() int {
	count := 0
	for _, f := range v.Fields {
		if f.Selected {
			count++
		}
	}
	return count
}
func (v *CloneView) targetCount() int {
	count := 0
	for _, g := range v.Targets {
		if g.Selected {
			count++
		}
	}
	return count
}
func (t cloneTarget) matches(query string) bool {
	return strings.Contains(strings.ToLower(t.Title), strings.ToLower(query)) || strings.Contains(itoa(t.ID), query)
}
func (t cloneTarget) keys() []string {
	var keys []string
	for _, c := range t.Changes {
		if c.Selected && c.Reason == "" {
			keys = append(keys, c.Key)
		}
	}
	return keys
}

func (s *Service) cloneTargets(ctx context.Context, owner cloneOwner, previous []cloneTarget) ([]cloneTarget, error) {
	chosen := map[int64]bool{}
	for _, t := range previous {
		chosen[t.ID] = t.Selected
	}
	targets := []cloneTarget{}
	for _, chat := range s.store.Chats() {
		if ctx.Err() != nil {
			return nil, bad("读取群列表超时，请重试")
		}
		if !chat.IsGroup() || chat.Removed || chat.ID == owner.source {
			continue
		}
		acc, err := s.Access(ctx, owner.actor, chat.ID, "view")
		if err != nil || acc.Member.User.ID != owner.actor || acc.Bot.User.ID != owner.bot || !acc.Member.IsManager() {
			continue
		}
		allowed := !acc.ReadOnly && acc.Bot.IsManager() && controlAllowed(acc.Member, s.store.Settings(chat.ID).ControlAccess)
		targets = append(targets, cloneTarget{ID: chat.ID, Title: cloneTitle(chat), Kind: chat.Type, Allowed: allowed, Selected: allowed && chosen[chat.ID]})
	}
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].Title == targets[j].Title {
			return targets[i].ID < targets[j].ID
		}
		return targets[i].Title < targets[j].Title
	})
	return targets, nil
}

func toggleCloneField(v *CloneView, cmd CloneCommand) error {
	if v.Stage != "fields" {
		return bad("请先返回配置选择页")
	}
	switch cmd.Action {
	case "common", "clear":
		for i, f := range v.Fields {
			v.Fields[i].Selected = cmd.Action == "common" && f.Common
		}
	case "field":
		for i, f := range v.Fields {
			if f.Key == cmd.Key {
				v.Fields[i].Selected = !f.Selected
				return nil
			}
		}
		return bad("未知的配置项")
	case "section":
		selected, found := true, false
		for _, f := range v.Fields {
			if f.Group == cmd.Key {
				found = true
				selected = selected && f.Selected
			}
		}
		if !found {
			return bad("未知配置分类")
		}
		for i, f := range v.Fields {
			if f.Group == cmd.Key {
				v.Fields[i].Selected = !selected
			}
		}
	case "list-mode":
		if cmd.Key != "merge" && cmd.Key != "replace" {
			return bad("无效的列表处理方式")
		}
		v.Replace = cmd.Key == "replace"
	}
	return nil
}

func toggleCloneTarget(v *CloneView, cmd CloneCommand) error {
	if v.Stage != "targets" {
		return bad("请先返回目标群选择页")
	}
	if cmd.Action == "search" {
		v.Search = clip(strings.TrimSpace(cmd.Key), 64)
		return nil
	}
	if cmd.Action == "all" {
		selected := true
		for _, t := range v.Targets {
			if t.Allowed && t.matches(v.Search) && !t.Selected {
				selected = false
				break
			}
		}
		for i, t := range v.Targets {
			if t.Allowed && t.matches(v.Search) {
				v.Targets[i].Selected = !selected
			}
		}
		return nil
	}
	for i, t := range v.Targets {
		if t.ID == cmd.Target && t.Allowed {
			v.Targets[i].Selected = !t.Selected
			return nil
		}
	}
	return denied("目标群不可选")
}

func toggleCloneChange(v *CloneView, cmd CloneCommand) error {
	if v.Stage != "preview" {
		return bad("请重新预览")
	}
	for _, t := range v.Targets {
		if !t.Selected || t.ID != cmd.Target || t.Reason != "" {
			continue
		}
		for i, c := range t.Changes {
			if c.Key == cmd.Key && c.Reason == "" {
				t.Changes[i].Selected = !c.Selected
				return nil
			}
		}
	}
	return bad("这项配置当前不可应用")
}

func (s *Service) CloneSettings(ctx context.Context, actor, sourceID int64, cmd CloneCommand) (CloneView, error) {
	owner := cloneOwner{s.botIdentity().ID, actor, sourceID}
	if actor <= 0 || sourceID >= 0 || owner.bot <= 0 {
		return CloneView{}, denied("请从管理面板进入群设置")
	}
	acc, err := s.cloneAccess(ctx, actor, sourceID)
	if err != nil {
		return CloneView{}, err
	}
	d := s.draftFor(owner)
	if !d.mu.TryLock() {
		return CloneView{}, bad("上一步正在处理，请稍后刷新")
	}
	defer d.mu.Unlock()
	available := s.aiAvailable()
	source := cloneDisplay(s.store.Settings(sourceID), available)
	if !controlAllowed(acc.Member, source.ControlAccess) || acc.Bot.User.ID != owner.bot {
		return CloneView{}, denied("来源群权限已变更")
	}
	v := &d.view
	if cmd.Action == "open" {
		if v.Revision == "" || v.aiAvailable != available || !source.UpdatedAt.Equal(d.sourceVersion) && v.Stage != "result" {
			*v = newCloneView(acc.Chat, source, available)
			v.Revision = rand.Text()
			d.sourceVersion = source.UpdatedAt
		}
		return v.snapshot(), nil
	}
	if cmd.Revision == "" || cmd.Revision != v.Revision {
		return CloneView{}, settingsConflict()
	}
	if cmd.Action != "reset" && (v.aiAvailable != available || !source.UpdatedAt.Equal(d.sourceVersion)) {
		return CloneView{}, settingsConflict()
	}
	switch cmd.Action {
	case "reset":
		*v = newCloneView(acc.Chat, source, available)
		d.sourceVersion = source.UpdatedAt
	case "field", "section", "common", "clear", "list-mode":
		err = toggleCloneField(v, cmd)
	case "search", "target", "all":
		err = toggleCloneTarget(v, cmd)
	case "change":
		err = toggleCloneChange(v, cmd)
	case "targets":
		if v.Stage != "fields" || v.fieldCount() == 0 {
			return CloneView{}, bad("请选择要复制的配置")
		}
		targets, lookupErr := s.cloneTargets(ctx, owner, v.Targets)
		if lookupErr != nil {
			return CloneView{}, lookupErr
		}
		v.Targets = targets
		v.Stage = "targets"
		v.Search = ""
	case "back":
		switch v.Stage {
		case "targets":
			v.Stage = "fields"
		case "preview":
			v.Stage = "targets"
		default:
			return CloneView{}, bad("请重新打开克隆配置")
		}
	case "preview":
		if v.Stage != "targets" || v.targetCount() == 0 {
			return CloneView{}, bad("请选择目标群")
		}
		for i := range v.Targets {
			target := &v.Targets[i]
			target.Changes = nil
			target.Reason = ""
			if target.Selected {
				s.previewClone(ctx, owner, source, target, v)
			}
		}
		v.Stage = "preview"
	case "apply":
		if v.Stage != "preview" || !slices.ContainsFunc(v.Targets, func(g cloneTarget) bool { return g.Selected && g.Reason == "" && len(g.keys()) > 0 }) {
			return CloneView{}, bad("请先预览并勾选要应用的变更")
		}
		if !s.tokenMu.TryLock() {
			return CloneView{}, bad("机器人正忙，请稍后重试")
		}
		defer s.tokenMu.Unlock()
		if owner.bot != s.botIdentity().ID {
			return CloneView{}, settingsConflict()
		}
		for i := range v.Targets {
			t := &v.Targets[i]
			if !t.Selected || t.Reason != "" {
				continue
			}
			keys := t.keys()
			if len(keys) == 0 {
				t.Reason = "没有待应用的设置"
				continue
			}
			if ctx.Err() != nil {
				t.Reason = "操作超时，请重新预览"
				continue
			}
			if err := s.applyClone(ctx, owner, source, t, v.Replace, keys, available); err != nil {
				t.Reason = cloneReason(err)
				continue
			}
			t.Applied = len(keys)
		}
		v.Stage = "result"
	default:
		return CloneView{}, bad("未知的克隆操作")
	}
	if err != nil {
		return CloneView{}, err
	}
	v.Revision = rand.Text()
	return v.snapshot(), nil
}

func cloneReason(err error) string {
	if errors.Is(err, store.ErrCloneChanged) {
		return "预览后设置已更新，请重新核对"
	}
	var op *OpError
	if errors.As(err, &op) {
		return op.Msg
	}
	return "保存失败，请重新读取后再试"
}

func (s *Service) checkCloneField(ctx context.Context, acc Access, src, dst model.Settings, key string, replace, available bool) (model.Settings, error) {
	// 替换普通规则时按可见列表计算差异，再把目标群原有的复核规则放回去。
	base := dst
	if !available && key == "rules" {
		base.ModerationRules = rulesByReview(dst.ModerationRules, false)
	}
	patch, err := clonePatch(src, base, key, replace)
	if err != nil {
		return dst, err
	}
	if !available {
		if err := patch.keepInactiveAI(dst); err != nil {
			return dst, err
		}
	}
	next := dst
	if err = applyCloneField(&next, src, key, patch); err != nil {
		return dst, err
	}
	if reflect.DeepEqual(dst, next) {
		return dst, nil
	}
	if next.VerifyType == "turnstile" && (key == "mode" || key == "verify" && next.VerifyEnabled) {
		if err := checkTurnstileMode(acc, s.turnstileAvailable(dst.ChatID)); err != nil {
			return dst, err
		}
	}
	if key == "screening" && acc.Chat.Type != "supergroup" {
		return dst, bad("仅超级群支持申请审核")
	}
	if (key == "mode" || key == "verify") && next.VerifyEnabled && !acc.Bot.Flags().CanRestrictMembers {
		return dst, denied("机器人缺少限制成员权限")
	}
	if key == "cleanup" && !acc.Bot.Flags().CanDeleteMessages && slices.ContainsFunc(systemKeys, func(k string) bool { return *systemField(&next.Cleanup, k) }) {
		return dst, denied("机器人缺少删除消息权限")
	}
	if err = s.checkPatchPermissions(ctx, acc, acc.Member.User.ID, dst, patch); err != nil {
		return dst, err
	}
	return next, nil
}

func (s *Service) previewClone(ctx context.Context, owner cloneOwner, source model.Settings, t *cloneTarget, v *CloneView) {
	acc, err := s.cloneAccess(ctx, owner.actor, t.ID)
	if err != nil {
		t.Reason = cloneReason(err)
		return
	}
	dst := s.store.Settings(t.ID)
	t.version = dst.UpdatedAt
	visible := cloneDisplay(dst, v.aiAvailable)
	for _, field := range v.Fields {
		if !field.Selected {
			continue
		}
		c := cloneChange{Key: field.Key, Label: field.Label, Before: cloneValue(visible, field.Key)}
		next, err := s.checkCloneField(ctx, acc, source, dst, field.Key, v.Replace, v.aiAvailable)
		switch {
		case err != nil:
			c.Reason = cloneReason(err)
		case reflect.DeepEqual(next, dst):
			c.Reason = "已相同"
		default:
			c.After = cloneValue(cloneDisplay(next, v.aiAvailable), field.Key)
			if c.Before == c.After {
				c.After += "（内容有变化）"
			}
			c.Selected = true
		}
		t.Changes = append(t.Changes, c)
	}
}

func (s *Service) applyClone(ctx context.Context, owner cloneOwner, source model.Settings, t *cloneTarget, replace bool, keys []string, available bool) error {
	if t.ID == owner.source || !t.Allowed {
		return denied("目标群不可用")
	}
	acc, err := s.cloneAccess(ctx, owner.actor, t.ID)
	if err != nil {
		return err
	}
	dst := s.store.Settings(t.ID)
	if !dst.UpdatedAt.Equal(t.version) || !source.UpdatedAt.Equal(s.store.Settings(owner.source).UpdatedAt) || t.Kind != acc.Chat.Type {
		return store.ErrCloneChanged
	}
	next := dst
	for _, key := range keys {
		updated, err := s.checkCloneField(ctx, acc, source, next, key, replace, available)
		if err != nil {
			return err
		}
		next = updated
	}
	if next.VerifyEnabled && (slices.Contains(keys, "verify") || slices.Contains(keys, "mode") || slices.Contains(keys, "questions")) {
		if next.VerifyType == "qa" && (trim(next.QAQuestion) == "" || len(next.QAAnswers) == 0) {
			return bad("问答缺少题目或答案，请一并勾选")
		}
		if next.VerifyType == "arcade" && s.verifyURL() == "" {
			return bad("小游戏需要配置 HTTPS 入口")
		}
	}
	if slices.Contains(keys, "night") {
		s.groupPermissionMu.Lock()
		defer s.groupPermissionMu.Unlock()
	}
	if slices.Contains(keys, "mode") || slices.Contains(keys, "verify") || slices.Contains(keys, "games") || slices.Contains(keys, "revival") {
		s.revivalMu.Lock()
		defer s.revivalMu.Unlock()
	}
	if next.VerifyType == "turnstile" && (slices.Contains(keys, "mode") || next.VerifyEnabled && slices.Contains(keys, "verify")) {
		if err := checkTurnstileMode(acc, s.turnstileAvailable(t.ID)); err != nil {
			return err
		}
	}
	if s.aiAvailable() != available {
		return settingsConflict()
	}
	_, err = s.store.CopySettings(owner.source, t.ID, source.UpdatedAt, t.version, func(current *model.Settings) error {
		if ctx.Err() != nil {
			return bad("本次操作超时")
		}
		if !controlAllowed(acc.Member, current.ControlAccess) {
			return denied("目标群权限已变化")
		}
		*current = next
		return nil
	})
	if err == nil {
		_ = s.store.AddAudit(t.ID, owner.actor, "settings_cloned", fmt.Sprintf("从群 %d 克隆 %d 项设置", owner.source, len(keys)))
	}
	return err
}
