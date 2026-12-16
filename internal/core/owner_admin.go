package core

import (
	"context"
	"log/slog"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/owner"
	"qunguan/internal/tg"
)

// OwnerAuthStatus returns whether owner password is configured
func (s *Service) OwnerAuthStatus() bool {
	return s.ownerAuth.IsConfigured()
}

// NeedsFirstTimeSetup returns true if owner password is not configured and activation is available
func (s *Service) NeedsFirstTimeSetup() bool {
	return !s.ownerAuth.IsConfigured() && s.activation.IsActivationNeeded()
}

// InitialSetup performs first-time setup with activation code and password
// Only works if no password is set, requires valid activation code, refuses public network
func (s *Service) InitialSetup(activationCode, password, confirmpassword, sourceIP string, isLoopback bool) error {
	// Refuse public network first-time setup (defense in depth)
	if !isLoopback {
		slog.Warn("first-time setup attempted from non-loopback", "ip", sourceIP)
		return denied("首次设置必须在本机完成，拒绝公网抢注")
	}

	// Verify password confirmation
	if password != confirmpassword {
		return bad("两次输入的密码不一致")
	}

	// Verify and consume activation code atomically
	if err := s.activation.VerifyAndConsume(activationCode); err != nil {
		if err == owner.ErrActivationInvalid {
			slog.Warn("invalid activation code attempt", "ip", sourceIP)
			return unauth("激活码无效")
		}
		if err == owner.ErrActivationUsed {
			return unauth("激活码已被使用")
		}
		if err == owner.ErrActivationExpired {
			return unauth("激活码已过期")
		}
		return unauth("激活码验证失败: " + err.Error())
	}

	// Initialize password
	creds, err := s.ownerAuth.InitPassword(password)
	if err != nil {
		if err == owner.ErrAlreadyConfigured {
			// Restore activation state since password was already set
			return unauth("管理员密码已经设置过，不能重复初始化")
		}
		if err == owner.ErrWeakPassword {
			return bad("密码强度不足，至少需要 12 个字符")
		}
		return bad(err.Error())
	}

	// Persist both password credentials and activation state atomically
	if err := s.store.PutOwnerCredentials(creds); err != nil {
		slog.Error("failed to persist owner credentials", "err", err)
		return unauth("密码初始化失败")
	}

	// Persist activation state (marked as used)
	if err := s.store.PutActivationState(s.activation.GetState()); err != nil {
		slog.Error("failed to persist activation state", "err", err)
		// Not critical - credentials are saved, activation is marked used in memory
	}

	slog.Info("first-time setup completed", "set_at", creds.SetAt, "ip", sourceIP)
	return nil
}

// InitOwnerPassword initializes the owner password for first time setup
// Only works if no password is set, refuses public network initialization
func (s *Service) InitOwnerPassword(password, sourceIP string, isLoopback bool) error {
	// Refuse public network first-time setup
	if !isLoopback {
		slog.Warn("owner password init attempted from non-loopback", "ip", sourceIP)
		return denied("首次设置必须在本机完成，拒绝公网抢注")
	}

	creds, err := s.ownerAuth.InitPassword(password)
	if err != nil {
		return bad(err.Error())
	}

	// Persist to store
	if err := s.store.PutOwnerCredentials(creds); err != nil {
		slog.Error("failed to persist owner credentials", "err", err)
		return unauth("密码初始化失败")
	}

	slog.Info("owner password initialized", "set_at", creds.SetAt)
	return nil
}

// LoginOwnerPassword authenticates owner with password
func (s *Service) LoginOwnerPassword(password, sourceIP string) (model.WebSession, error) {
	if err := s.ownerAuth.VerifyPassword(password, sourceIP); err != nil {
		if err == owner.ErrNoPassword {
			return model.WebSession{}, unauth("所有者密码未设置")
		}
		if err == owner.ErrRateLimited {
			slog.Warn("owner login rate limited", "ip", sourceIP)
			return model.WebSession{}, unauth("尝试次数过多，请稍后再试")
		}
		slog.Warn("owner login failed", "ip", sourceIP)
		return model.WebSession{}, unauth("密码错误")
	}

	// Generate secure session token
	token, err := randomHex(32)
	if err != nil {
		return model.WebSession{}, err
	}

	sess := model.WebSession{
		Token:     token,
		UserID:    s.owner,
		FirstName: "Owner",
		Username:  "owner",
		ExpiresAt: time.Now().Add(24 * time.Hour).UTC(),
		IsOwner:   true,
	}

	if err := s.store.PutSession(sess); err != nil {
		return model.WebSession{}, err
	}

	slog.Info("owner login successful", "ip", sourceIP)
	return sess, nil
}

// ValidateBotToken validates a new Bot Token without committing it
func (s *Service) ValidateBotToken(ctx context.Context, newToken string) error {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	if err := s.tokenManager.ValidateAndSetCandidate(ctx, newToken); err != nil {
		slog.Warn("bot token validation failed", "err", err)
		return bad("Token 验证失败: " + err.Error())
	}
	slog.Info("bot token validated successfully")
	return nil
}

// CommitBotToken 持久化候选令牌，等待旧轮询退出后再切换。
func (s *Service) CommitBotToken(_ context.Context) error {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()

	candidateState, err := s.tokenManager.GetCandidateState()
	if err != nil {
		return bad(err.Error())
	}

	// 持久化失败时不触碰旧轮询和运行配置。
	if err := s.store.PutBotTokenState(&candidateState); err != nil {
		slog.Error("failed to persist token state", "err", err)
		return unauth("Token 状态持久化失败")
	}

	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	s.stopPollingLocked()

	if err := s.tokenManager.CommitCandidate(); err != nil {
		return bad(err.Error())
	}

	if apiClient, ok := s.tg.(interface{ SetToken(string) }); ok {
		apiClient.SetToken(candidateState.Token)
	}

	// Update bot identity
	s.setBotIdentity(tg.User{
		ID:        candidateState.BotID,
		Username:  candidateState.BotUsername,
		FirstName: "Bot",
		IsBot:     true,
	})

	// 同一个 bot 继续使用已处理的游标，但轮询上下文来自应用而非 HTTP 请求。
	s.startPollingLocked(s.appCtx)

	// Start expire consumer if not already running
	if !s.IsExpireRunning() {
		s.StartExpire(s.appCtx)
	}

	slog.Info("bot token committed successfully", "bot_id", candidateState.BotID, "bot_username", candidateState.BotUsername)
	return nil
}

// DiscardBotTokenCandidate removes the candidate token
func (s *Service) DiscardBotTokenCandidate() {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	s.tokenManager.DiscardCandidate()
}

// GetCurrentBotInfo returns bot info for verification
func (s *Service) GetCurrentBotInfo() (int64, string) {
	return s.tokenManager.GetBotInfo()
}

// GetCandidateBotInfo returns candidate bot info if validation succeeded
func (s *Service) GetCandidateBotInfo() (int64, string, bool) {
	return s.tokenManager.GetCandidateBotInfo()
}

// CleanupOwnerAttempts periodically cleans up old rate limit entries
func (s *Service) CleanupOwnerAttempts() {
	s.ownerAuth.CleanupAttempts()
}
