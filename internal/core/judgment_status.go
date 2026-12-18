package core

import (
	"context"
	"errors"

	"qunguan/internal/jev"
	"qunguan/internal/model"
)

// JEVStatus 是群管理员可见的运行参数。系统连通测试不计入业务判断。
type JEVStatus struct {
	Configured   bool   `json:"configured"`
	Model        string `json:"model"`
	DefaultModel string `json:"default_model"`
	TimeoutMS    int    `json:"timeout_ms"`
	Last         string `json:"last"`
}

type judgmentStatus struct {
	model string
	label string
}

func judgeDefaults(judge jev.Judge) (string, int) {
	if client, ok := judge.(*jev.Client); ok {
		return client.Defaults()
	}
	return jev.DefaultModel, jev.DefaultTimeoutMS
}

func (s *Service) judgmentStatus(st model.Settings) JEVStatus {
	s.jevMu.RLock()
	defer s.jevMu.RUnlock()
	name, timeout := judgeDefaults(s.jev)
	_, disabled := s.jev.(jev.Disabled)
	status := JEVStatus{Configured: !disabled && s.jev != nil, Model: name, DefaultModel: name, TimeoutMS: timeout, Last: "已配置，暂无判断"}
	if st.JEVModel != "" {
		status.Model = st.JEVModel
	}
	if s.store.Policy().PauseAI {
		status.Last = "平台已暂停 AI 审核"
	} else if !status.Configured {
		status.Last = "未配置"
	} else if last, ok := s.lastJudgments[st.ChatID]; ok && last.model == st.JEVModel {
		status.Last = last.label
	}
	return status
}

// 只保留每群最近一次业务结果的类别，旧客户端返回的结果不能覆盖新配置。
func (s *Service) judgeContent(ctx context.Context, req jev.Request) (jev.Result, error) {
	if s.store.Policy().PauseAI {
		return jev.Result{}, errors.New("平台已暂停 AI 审核")
	}
	s.jevMu.RLock()
	judge, revision := s.jev, s.jevRevision
	s.jevMu.RUnlock()
	result, err := judge.Judge(ctx, req)
	if s.store.Policy().PauseAI {
		return jev.Result{}, errors.New("平台已暂停 AI 审核")
	}
	var label string
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		label = "最近超时"
	case err != nil:
		label = "最近失败或响应无效"
	case result.Provider == jev.LocalProvider:
		label = "最近成功 · 本地模拟"
	case result.LiveModel:
		label = "最近成功 · 在线模型"
	default:
		label = "最近成功 · 未声明在线模型"
	}
	s.jevMu.Lock()
	defer s.jevMu.Unlock()
	if revision == s.jevRevision {
		if s.lastJudgments == nil {
			s.lastJudgments = make(map[int64]judgmentStatus)
		}
		s.lastJudgments[req.ChatID] = judgmentStatus{model: req.Model, label: label}
	}
	return result, err
}
