package core

import (
	"context"
	"log/slog"
	"time"

	"qunguan/internal/tg"
)

// StartPolling 启动轮询，若已有轮询则先等待它退出。
func (s *Service) StartPolling(ctx context.Context) {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	s.stopPollingLocked()
	s.pollOffset = 0
	s.startPollingLocked(ctx)
}

func (s *Service) startPollingLocked(ctx context.Context) {
	pollCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.pollCancel = cancel
	s.pollDone = done

	go func() {
		defer close(done)
		s.poll(pollCtx)
	}()
	slog.Info("polling started")
}

// StopPolling 取消轮询并等待其退出。
func (s *Service) StopPolling() {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	s.stopPollingLocked()
}

func (s *Service) stopPollingLocked() {
	if s.pollCancel != nil {
		s.pollCancel()
		<-s.pollDone
		s.pollCancel = nil
		s.pollDone = nil
		slog.Info("polling stopped")
	}
}

// IsPolling 报告轮询协程是否仍在运行。
func (s *Service) IsPolling() bool {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	select {
	case <-s.pollDone:
		return false
	default:
		return s.pollDone != nil
	}
}

func (s *Service) poll(ctx context.Context) {
	menus := s.newMenuQueue(ctx)
	defer s.pages.Clear()
	defer menus.wg.Wait()
	if api, ok := s.tg.(tg.CommandMenuAPI); ok {
		menus.wg.Go(func() { syncCommandMenus(ctx, api) })
	}
	for ctx.Err() == nil {
		updates, err := s.tg.GetUpdates(ctx, s.pollOffset, 25)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			category, status := tg.ClassifyError(err)
			slog.Warn("getUpdates failed", "category", category, "status", status)
			continue
		}
		for _, u := range updates {
			if ctx.Err() != nil {
				return
			}
			if u.UpdateID >= s.pollOffset {
				s.pollOffset = u.UpdateID + 1
			}
			if !menus.offer(ctx, s, u) {
				s.HandleUpdate(ctx, u)
			}
		}
	}
}

var privateBotCommands = []tg.BotCommand{
	{Command: "start", Description: "打开群管助手"},
	{Command: "revive", Description: "查看受限群聊，挑战小游戏复活"},
	{Command: "manage", Description: "打开群管小程序"},
}

var groupBotCommands = []tg.BotCommand{
	{Command: "mute", Description: "禁言成员（默认永久，可加分钟数）"},
	{Command: "unmute", Description: "解除禁言"},
	{Command: "kick", Description: "踢出成员"},
	{Command: "ban", Description: "回复成员消息封禁"},
}

// 轮询启动和切换机器人时同步各聊天范围的命令菜单。旧的默认与管理员作用域
// 直接清空，群聊只保留四个管理命令，私聊只保留面板与复活入口。
func syncCommandMenus(ctx context.Context, api tg.CommandMenuAPI) {
	for _, language := range []string{"", "zh"} {
		for _, scope := range []string{"default", "all_chat_administrators"} {
			request, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := api.DeleteCommands(request, scope, language)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				category, status := tg.ClassifyError(err)
				slog.Warn("清理命令菜单失败", "scope", scope, "language", language, "category", category, "status", status)
			}
		}
		for _, item := range []struct {
			scope    string
			commands []tg.BotCommand
		}{
			{"all_group_chats", groupBotCommands},
			{"all_private_chats", privateBotCommands},
		} {
			request, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := api.SetCommands(request, item.scope, language, item.commands)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				category, status := tg.ClassifyError(err)
				slog.Warn("同步命令菜单失败", "scope", item.scope, "language", language, "category", category, "status", status)
			}
		}
	}
}

// StartExpire starts the expiration consumer if not already running
func (s *Service) StartExpire(ctx context.Context) {
	s.expireMu.Lock()
	defer s.expireMu.Unlock()

	// Stop existing expire if any
	if s.expireCancel != nil {
		s.expireCancel()
		s.expireCancel = nil
	}

	// Create new context for expire
	expireCtx, cancel := context.WithCancel(ctx)
	s.expireCtx = expireCtx
	s.expireCancel = cancel

	// Start expire goroutine
	go runMaintenance(expireCtx, time.Second, s.Expire)
	go runMaintenance(expireCtx, time.Minute, s.maintainGroups)
	go runMaintenance(expireCtx, time.Second, s.deleteDueMessages)
	go runMaintenance(expireCtx, time.Second, s.pruneRateLimits)
	go runMaintenance(expireCtx, time.Minute, func(ctx context.Context) {
		if err := s.store.Repeats.Prune(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.Error("回收复读记录失败", "err", err)
		}
	})
	go runMaintenance(expireCtx, time.Second, s.runActivities)
	slog.Info("expire consumer started")
}

// StopExpire stops the expiration consumer
func (s *Service) StopExpire() {
	s.expireMu.Lock()
	defer s.expireMu.Unlock()

	if s.expireCancel != nil {
		s.expireCancel()
		s.expireCancel = nil
		slog.Info("expire consumer stopped")
	}
}

// IsExpireRunning returns whether expire consumer is currently active
func (s *Service) IsExpireRunning() bool {
	s.expireMu.Lock()
	defer s.expireMu.Unlock()
	return s.expireCancel != nil
}

// 各类任务单独计时，群权限、人数查询与提醒删除不会阻塞验证超时处理。
func runMaintenance(ctx context.Context, interval time.Duration, work func(context.Context)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	if ctx.Err() == nil {
		work(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			work(ctx)
		}
	}
}
