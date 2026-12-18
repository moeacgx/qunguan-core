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
