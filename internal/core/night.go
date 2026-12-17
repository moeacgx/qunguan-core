package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func settingsFingerprint(value any) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:8])
}

func normalizeNight(n model.NightMode) model.NightMode {
	if n.Mode == "" {
		return model.DefaultNightMode()
	}
	return n
}

func clockMinutes(clock string) (int, error) {
	p := strings.Split(clock, ":")
	if len(p) > 2 || len(p) == 0 || p[0] == "" {
		return 0, bad("时间格式应为 00:00")
	}
	hour, err := strconv.Atoi(p[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, bad("小时需为 0 到 23")
	}
	minute := 0
	if len(p) == 2 {
		minute, err = strconv.Atoi(p[1])
		if err != nil || minute < 0 || minute > 59 {
			return 0, bad("分钟需为 0 到 59")
		}
	}
	return hour*60 + minute, nil
}

func validateNight(n model.NightMode) (model.NightMode, error) {
	if n.Mode != "mute" && n.Mode != "media" {
		return n, bad("夜间模式需为全员禁言或禁止媒体")
	}
	start, err := clockMinutes(n.Start)
	if err != nil {
		return n, err
	}
	end, err := clockMinutes(n.End)
	if err != nil {
		return n, err
	}
	if start == end {
		return n, bad("开始和结束时间需要不同")
	}
	if _, err := time.LoadLocation(n.Timezone); err != nil || n.Timezone == "" || len(n.Timezone) > 64 || n.Timezone == "Local" {
		return n, bad("请填写 IANA 时区，例如 Asia/Shanghai 或 Europe/Berlin")
	}
	n.Start, n.End = fmt.Sprintf("%02d:%02d", start/60, start%60), fmt.Sprintf("%02d:%02d", end/60, end%60)
	return n, nil
}

func nightActive(n model.NightMode, now time.Time) bool {
	if !n.Enabled {
		return false
	}
	zone, err := time.LoadLocation(n.Timezone)
	if err != nil {
		return false
	}
	start, startErr := clockMinutes(n.Start)
	end, endErr := clockMinutes(n.End)
	if startErr != nil || endErr != nil || start == end {
		return false
	}
	local := now.In(zone)
	minute := local.Hour()*60 + local.Minute()
	if start < end {
		return minute >= start && minute < end
	}
	return minute >= start || minute < end
}

func nightPermissions(prior model.Permissions, mode string) model.Permissions {
	return model.Permissions{
		CanSendMessages:       mode == "media" && prior.CanSendMessages,
		CanAddWebPagePreviews: mode == "media" && prior.CanAddWebPagePreviews,
		CanInviteUsers:        prior.CanInviteUsers, CanPinMessages: prior.CanPinMessages,
		CanChangeInfo: prior.CanChangeInfo, CanManageTopics: prior.CanManageTopics,
	}
}

func nightWindow(n model.NightMode, now time.Time) string {
	zone, err := time.LoadLocation(n.Timezone)
	if err != nil {
		return ""
	}
	local := now.In(zone)
	start, _ := clockMinutes(n.Start)
	end, _ := clockMinutes(n.End)
	if start > end && local.Hour()*60+local.Minute() < end {
		local = local.AddDate(0, 0, -1)
	}
	return local.Format("2006-01-02")
}

func (s *Service) reconcileNight(ctx context.Context, chatID int64) {
	s.groupPermissionMu.Lock()
	defer s.groupPermissionMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	n := normalizeNight(s.store.Settings(chatID).NightMode)
	wanted := nightActive(n, time.Now())
	lock, hasLock := s.store.NightLock(chatID)
	if !wanted && !hasLock {
		return
	}
	requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	bot, err := s.tg.GetChatMember(requestCtx, chatID, s.botIdentity().ID)
	if err != nil || !bot.IsManager() || !bot.Flags().CanRestrictMembers {
		s.modlog(chatID, 0, "night", "skipped_no_bot_permission", "夜间模式无法确认机器人限制成员权限")
		return
	}
	chat, err := s.tg.GetChat(requestCtx, chatID)
	if err != nil || chat.Permissions == nil {
		s.modlog(chatID, 0, "night", "skipped_unavailable", "夜间模式未获取到群权限")
		return
	}
	current := *chat.Permissions
	signature := settingsFingerprint(n)
	if hasLock {
		if lock.Suspended {
			if !wanted || nightWindow(n, time.Now()) != lock.Window {
				_ = s.store.PutNightLock(chatID, nil)
			}
			return
		}
		// 首次写入的意图先落盘，响应丢失和重启均通过真实权限确认。
		if lock.Pending && current == lock.Applied {
			lock.Pending = false
			if err := s.store.PutNightLock(chatID, &lock); err != nil {
				return
			}
		}
		if lock.Pending && current == lock.BeforeApply {
			if wanted && signature == lock.Signature {
				s.applyNight(requestCtx, chatID, lock)
				return
			}
			lock.Applied = current
			lock.Pending = false
		}
		if current != lock.Applied {
			lock.Suspended = true
			if err := s.store.PutNightLock(chatID, &lock); err == nil {
				s.modlog(chatID, 0, "night", "manual_override", "群权限已人工修改，本轮夜间模式暂停，保留当前权限")
			}
			return
		}
		if wanted {
			if signature == lock.Signature {
				return
			}
			// 时段内改配置直接应用新的限制，始终保留第一次接管前的权限。
			lock.BeforeApply = current
			lock.Applied = nightPermissions(lock.Prior, n.Mode)
			lock.Pending = lock.Applied != current
			lock.Signature, lock.Notify, lock.Window = signature, n.Notify, nightWindow(n, time.Now())
			if err := s.store.PutNightLock(chatID, &lock); err == nil && lock.Pending {
				s.applyNight(requestCtx, chatID, lock)
			}
			return
		}
		if current == lock.Prior {
			_ = s.store.PutNightLock(chatID, nil)
			return
		}
		if err := s.tg.SetChatPermissions(requestCtx, chatID, lock.Prior); err != nil {
			s.modlog(chatID, 0, "night", "restore_failed", "夜间权限恢复失败，下次维护重试")
			return
		}
		if err := s.store.PutNightLock(chatID, nil); err != nil {
			return
		}
		s.modlog(chatID, 0, "night", "restored", "已恢复夜间模式开始前的群权限")
		if lock.Notify {
			_, _ = s.tg.SendMessage(requestCtx, chatID, "☀️ 夜间模式已结束，已恢复原群权限。", nil)
		}

		return
	}
	if !wanted {
		return
	}
	lock = model.NightLock{Prior: current, BeforeApply: current, Applied: nightPermissions(current, n.Mode), Signature: signature, Pending: true, Notify: n.Notify, Window: nightWindow(n, time.Now())}
	if lock.Applied == current {
		lock.Pending = false
		_ = s.store.PutNightLock(chatID, &lock)
		return
	}
	if err := s.store.PutNightLock(chatID, &lock); err != nil {
		return
	}
	s.applyNight(requestCtx, chatID, lock)
}

func (s *Service) applyNight(ctx context.Context, chatID int64, lock model.NightLock) {
	if err := s.tg.SetChatPermissions(ctx, chatID, lock.Applied); err != nil {
		s.modlog(chatID, 0, "night", "apply_failed", "夜间权限设置失败，下次维护重试")
		return
	}
	lock.Pending = false
	if err := s.store.PutNightLock(chatID, &lock); err != nil {
		return
	}
	s.modlog(chatID, 0, "night", "applied", "已应用夜间群权限")
	if lock.Notify {
		_, _ = s.tg.SendMessage(ctx, chatID, "🌙 夜间模式已开始，本时段按群设置限制发言。", nil)
	}
}

func renderNight(head, id string, st model.Settings) (string, *tg.InlineKeyboard) {
	n := normalizeNight(st.NightMode)
	mode := "全员禁言"
	if n.Mode == "media" {
		mode = "禁止媒体"
	}
	hash := settingsFingerprint(n)
	body := fmt.Sprintf("%s\n\n🌙 夜间模式\n状态：%s\n模式：%s\n时段：%s—%s\n时区：%s\n开始与结束通知：%s\n按分钟检查，设置保存后自动生效。", head, onOff(n.Enabled), mode, n.Start, n.End, esc(n.Timezone), onOff(n.Notify))
	return body, two(
		btn(toggleText(n.Enabled, "🌙 夜间模式"), "nm:"+id+":enabled:"+boolBit(!n.Enabled)+":"+hash),
		btn(markIcon(n.Mode == "mute", "🤫", "全员禁言"), "nm:"+id+":mode:mute:"+hash),
		btn(markIcon(n.Mode == "media", "🖼️", "禁止媒体"), "nm:"+id+":mode:media:"+hash),
		btn("⏱️ 设置时段", "nm:"+id+":time:input:"+hash),
		btn("🌐 设置时区", "nm:"+id+":zone:input:"+hash),
		btn(toggleText(n.Notify, "🔔 开始与结束通知"), "nm:"+id+":notify:"+boolBit(!n.Notify)+":"+hash),
		btn("↩️ 返回", "home:"+id))
}

func (s *Service) cbNight(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	p := strings.Split(rest, ":")
	if len(p) != 4 {
		return bad("夜间模式按钮无效")
	}
	chatID, err := parseChatID(p[0])
	if err != nil {
		return bad("聊天无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	if _, err := s.Access(ctx, q.From.ID, chatID, "settings"); err != nil {
		return err
	}
	expected := normalizeNight(s.store.Settings(chatID).NightMode)
	if settingsFingerprint(expected) != p[3] {
		return settingsConflict()
	}
	next := expected
	switch p[1] {
	case "enabled", "notify":
		if p[2] != "0" && p[2] != "1" {
			return bad("按钮无效")
		}
		if p[1] == "enabled" {
			next.Enabled = p[2] == "1"
		} else {
			next.Notify = p[2] == "1"
		}
	case "mode":
		next.Mode = p[2]
	case "time", "zone":
		raw, _ := json.Marshal(expected)
		return s.promptToolInput(ctx, q.From.ID, privateID, chatID, "night-"+p[1], string(raw))
	default:
		return bad("夜间模式按钮无效")
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{NightMode: &next, ExpectedNightMode: &expected}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "night")
}
