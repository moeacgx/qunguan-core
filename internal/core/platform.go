package core

import (
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/store"
)

func (s *Service) PublicBase() string { return strings.TrimRight(s.publicBase, "/") }

// 允许小程序使用独立域名，平台后台仍可绑定本机。两种小程序共用一个来源。
func (s *Service) miniURL(route string) string {
	base := strings.TrimRight(s.miniBase, "/")
	if s.miniBase == "" {
		base = s.PublicBase()
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.ContainsAny(base, "?#") {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ""
	}
	if ip, err := netip.ParseAddr(host); err == nil && (!ip.IsGlobalUnicast() || ip.IsPrivate()) {
		return ""
	}
	return base + route
}

func (s *Service) MiniAppURL() string { return s.miniURL("/manage") }

func (s *Service) SavePolicy(policy model.PlatformPolicy) error {
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if err := s.store.SavePolicy(policy); err != nil {
		return bad(err.Error())
	}
	s.PlatformAudit("修改全局接入与功能开关")
	return nil
}
func (s *Service) PlatformAudit(detail string) { _ = s.store.AddAudit(0, s.owner, "platform", detail) }

// 与发言、入群及频道审核的执行条件一致，仅直接处理时跳过模型。
func usesModel(chat model.Chat, st model.Settings) bool {
	if st.AdEnabled || st.KeywordEnabled && len(st.Keywords) > 0 {
		return true
	}
	if chat.IsChannel() {
		for _, rule := range st.ModerationRules {
			if !rule.Disabled && rule.Mode == "review" && rule.AppliesTo("message") {
				return true
			}
		}
		return false
	}
	speech := st.SpeechChecks
	request := st.JoinRequestScreening
	return st.AntiSpam.Filters["ai"] || usesProfileJEV(st.NicknameEnabled, st.BioEnabled, st.ProfileReview) ||
		st.MessageCheckEnabled && (messageMode(st) == checkJEV || usesProfileJEV(speech.CheckNickname, speech.CheckBio, speech.ProfileReview)) ||
		request.Enabled && usesProfileJEV(request.CheckNickname, request.CheckBio, request.ProfileReview)
}

// 概览只读取接入信息和配置摘要，不触发按群网络查询。
func (s *Service) PlatformOverview() map[string]any {
	entries := []map[string]any{}
	chats := s.store.Chats()
	sort.Slice(chats, func(i, j int) bool { return chats[i].UpdatedAt.After(chats[j].UpdatedAt) })
	policy := s.store.Policy()
	status := s.GetSystemStatus()
	installed := status.JEVState == "running"
	for _, c := range chats {
		if !c.IsGroup() && !c.IsChannel() {
			continue
		}
		st := s.publicSettings(s.store.Settings(c.ID))
		ai := usesModel(c, st)
		entries = append(entries, map[string]any{
			"id": c.ID, "title": c.Title, "type": c.Type, "removed": c.Removed, "bot_status": c.BotStatus,
			"template": st.TemplateRevision, "ai": ai, "ai_active": ai && installed && !policy.PauseAI && !c.Removed,
			"quiz": st.VerifyEnabled, "seconds": st.VerifyTimeoutSec, "limit": rateLimitSummary(st.RateLimit),
			"speech": st.MessageCheckEnabled, "revival": st.RevivalEnabled, "approval": st.AdminApproval,
			"rules": len(st.ModerationRules),
		})
	}
	var todayReviews int64
	reviewKinds := make(map[string]int64)
	var recent []model.Audit
	s.store.View(func(st *store.State) {
		if st.ReviewDay == time.Now().Format("2006-01-02") {
			for kind, count := range st.ReviewKinds {
				reviewKinds[kind] = count
				todayReviews += count
			}
		}
		for i := len(st.Audits) - 1; i >= 0 && len(recent) < 100; i-- {
			e := st.Audits[i]
			if e.Kind == "platform" || e.Kind == "bot_joined" || e.Kind == "bot_removed" || e.Kind == "bot_permissions" {
				recent = append(recent, e)
			}
		}
	})
	return map[string]any{
		"today_reviews": todayReviews, "review_kinds": reviewKinds, "policy": policy,
		"entries": entries, "activity": recent, "status": status, "mini_url": s.MiniAppURL(),
		"template": s.GetGlobalDefaults().Revision, "as_of": time.Now().UTC(),
	}
}
