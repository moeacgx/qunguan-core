package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"qunguan/internal/config"
	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
	"qunguan/internal/web"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("startup failed", "phase", "configuration")
		os.Exit(1)
	}
	if cfg.LocalFixture {
		slog.Warn("本地夹具登录已开启。这不是生产认证，生产必须关闭 QG_LOCAL_FIXTURE")
	}
	st, err := store.Open(cfg.DataFile)
	if err != nil {
		slog.Error("startup failed", "phase", "storage")
		os.Exit(1)
	}
	defer st.Repeats.Close()
	api := tg.New(cfg.APIBase, cfg.Token)
	var judge jev.Judge = jev.Disabled{}
	if cfg.JEVBase != "" {
		judge = jev.New(cfg.JEVBase, cfg.JEVKey, cfg.JEVModel, cfg.JEVTimeout)
		slog.Info("judgment endpoint configured", "model", cfg.JEVModel)
	} else {
		slog.Warn("模型接口未配置,检查项不会处罚")
	}

	// Create application lifecycle context
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var svc *core.Service
	tokenFromEnv := cfg.Token
	tokenFromStore := st.BotTokenState()

	// Determine which token to use:
	// - If store has persisted token, ALWAYS use it (web commits take precedence)
	// - Otherwise, use environment token (bootstrap only)
	var activeToken string
	if tokenFromStore != nil {
		activeToken = tokenFromStore.Token
		slog.Info("恢复持久化 Token", "bot_id", tokenFromStore.BotID, "bot_username", tokenFromStore.BotUsername)
		if tokenFromEnv != "" && tokenFromEnv != activeToken {
			slog.Warn("忽略环境变量 QG_BOT_TOKEN: 已有持久化 Token (网页提交优先)")
		}
	} else if tokenFromEnv != "" {
		activeToken = tokenFromEnv
		slog.Info("使用环境变量 Token (首次启动)")
	}

	if activeToken != "" {
		// Update API client with active token
		api = tg.New(cfg.APIBase, activeToken)

		var svcErr error
		svc, svcErr = core.New(st, api, judge, core.Options{
			Token: activeToken, OwnerID: cfg.OwnerID, PublicBase: cfg.PublicBase, MiniBase: cfg.MiniBase,
			TurnstileMasterKey: cfg.TurnstileMasterKey,
			LocalFixture:       cfg.LocalFixture, SimSignURL: cfg.SimSignURL, SimSignSecret: cfg.SimSignSecret,
			Fixtures: cfg.Fixtures, APIBase: cfg.APIBase, AppContext: ctx,
			TelegramAPIID: cfg.TelegramAPIID, TelegramAPIHash: cfg.TelegramAPIHash,
		})
		if svcErr != nil {
			category, status := tg.ClassifyError(svcErr)
			slog.Error("startup failed", "phase", "bot_api", "category", category, "status", status)
			os.Exit(1)
		}
	} else {
		// Bootstrap mode: no token yet, service will be limited
		slog.Warn("启动无 Token 模式: Web 可用但 Bot 功能受限，请通过所有者登录设置 Token")
		var svcErr error
		svc, svcErr = core.NewNoToken(st, api, judge, core.Options{
			Token: "", OwnerID: cfg.OwnerID, PublicBase: cfg.PublicBase, MiniBase: cfg.MiniBase,
			TurnstileMasterKey: cfg.TurnstileMasterKey,
			LocalFixture:       cfg.LocalFixture, SimSignURL: cfg.SimSignURL, SimSignSecret: cfg.SimSignSecret,
			Fixtures: cfg.Fixtures, APIBase: cfg.APIBase, AppContext: ctx,
			TelegramAPIID: cfg.TelegramAPIID, TelegramAPIHash: cfg.TelegramAPIHash,
		})
		if svcErr != nil {
			slog.Error("startup failed", "phase", "init")
			os.Exit(1)
		}
	}

	// 首次部署可从受保护的文件导入。已有平台配置优先，重启时不会覆盖后台更新。
	if path := os.Getenv("QG_TURNSTILE_BOOTSTRAP_FILE"); path != "" && svc.PlatformTurnstile().Revision == 0 {
		var widget struct {
			SiteKey string `json:"site_key"`
			Secret  string `json:"secret"`
		}
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &widget) != nil || svc.PutPlatformTurnstile(widget.SiteKey, widget.Secret, 0) != nil {
			slog.Error("启动时导入平台人机验证配置失败")
			os.Exit(1)
		}
		slog.Info("已加密保存平台人机验证配置")
	}

	// Start polling and expiration if we have an active token
	if activeToken != "" {
		svc.StartPolling(ctx)
		svc.StartExpire(ctx)
	}
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: web.New(svc, cfg.LocalFixture, cfg.OwnerID)}
	go func() {
		slog.Info("web", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("web listener failed", "category", "listen")
			stop()
		}
	}()
	<-ctx.Done()
	svc.StopPolling() // Gracefully stop polling
	svc.StopExpire()  // Gracefully stop expire
	shctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shctx)
}
