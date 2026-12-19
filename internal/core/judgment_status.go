package core

import (
	"context"
	"errors"

	"qunguan/internal/jev"
)

// 群管理只需要知道当前是否可用，模型配置和诊断由平台后台展示。
type JEVStatus struct {
	Configured bool `json:"configured"`
}

func judgeConfigured(judge jev.Judge) bool {
	switch client := judge.(type) {
	case nil, jev.Disabled, *jev.Disabled:
		return false
	case *jev.Client:
		return client.Configured()
	default:
		return true
	}
}

func (s *Service) aiAvailable() bool {
	return judgeConfigured(s.judge()) && !s.store.Policy().PauseAI
}

func judgeDefaults(judge jev.Judge) (string, int) {
	if client, ok := judge.(*jev.Client); ok {
		return client.Defaults()
	}
	return jev.DefaultModel, jev.DefaultTimeoutMS
}

// 所有业务请求在发送前检查平台开关，切换配置后丢弃旧请求返回的结论。
func (s *Service) judgeContent(ctx context.Context, req jev.Request) (jev.Result, error) {
	s.jevMu.RLock()
	judge, revision := s.jev, s.jevRevision
	s.jevMu.RUnlock()
	if !judgeConfigured(judge) || s.store.Policy().PauseAI {
		return jev.Result{}, errors.New("当前仅使用直接规则")
	}
	result, err := judge.Judge(ctx, req)
	s.jevMu.RLock()
	changed := s.jevRevision != revision
	s.jevMu.RUnlock()
	if changed || s.store.Policy().PauseAI {
		return jev.Result{}, errors.New("审核设置已更新，跳过本次复核")
	}
	return result, err
}
