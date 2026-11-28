package main

import (
	"context"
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
	api := tg.New(cfg.APIBase, cfg.Token)
	var judge jev.Judge = jev.Disabled{}
	if cfg.JEVBase != "" {
		judge = jev.New(cfg.JEVBase, cfg.JEVKey, cfg.JEVModel, cfg.JEVTimeout)
		slog.Info("judgment endpoint configured", "model", cfg.JEVModel)
	} else {
		slog.Warn("模型接口未配置，检查项不会处罚")
	}
	svc, err := core.New(st, api, judge, core.Options{
		Token: cfg.Token, OwnerID: cfg.OwnerID, PublicBase: cfg.PublicBase,
		LocalFixture: cfg.LocalFixture, SimSignURL: cfg.SimSignURL, SimSignSecret: cfg.SimSignSecret,
		Fixtures: cfg.Fixtures,
	})
	if err != nil {
		category, status := tg.ClassifyError(err)
		slog.Error("startup failed", "phase", "bot_api", "category", category, "status", status)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go poll(ctx, api, svc)
	go expire(ctx, svc)
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: web.New(svc, cfg.LocalFixture, cfg.OwnerID)}
	go func() {
		slog.Info("web", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("web listener failed", "category", "listen")
			stop()
		}
	}()
	<-ctx.Done()
	shctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shctx)
}

func poll(ctx context.Context, api *tg.Client, svc *core.Service) {
	var offset int64
	for ctx.Err() == nil {
		updates, err := api.GetUpdates(ctx, offset, 25)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			category, status := tg.ClassifyError(err)
			slog.Warn("getUpdates failed", "category", category, "status", status)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		for _, u := range updates {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			svc.HandleUpdate(ctx, u)
		}
	}
}

func expire(ctx context.Context, svc *core.Service) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			svc.Expire(ctx)
		}
	}
}
