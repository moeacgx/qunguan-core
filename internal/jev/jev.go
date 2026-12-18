// Package jev calls a replaceable judgment endpoint.
// Transport errors, timeouts, and unusable payloads are returned as errors.
// Callers must not punish on error. This package has no local word lists.
package jev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	DefaultModel     = "jev-guard"
	DefaultTimeoutMS = 1500
	MaxTimeoutMS     = 10000
)

type Request struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	ChatID int64  `json:"chat_id"`
	UserID int64  `json:"user_id"`
	Model  string `json:"model"`
	Policy Policy `json:"policy"`
}

// 提示词和成员输入分开传递。服务端通过 matched 返回命中的规则编号。
type Prompt struct {
	ID          string `json:"id"`
	Instruction string `json:"instruction"`
}

type Policy struct {
	Prompts  []Prompt `json:"prompts,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
}

// LocalProvider is the name of the local stand-in. A response that uses this
// provider and also claims live_model=true is rejected so the stub cannot be
// mistaken for an online model.
const LocalProvider = "local-jev-stub"

type Result struct {
	OK        bool     `json:"ok"`
	Action    string   `json:"action"`
	Reason    string   `json:"reason"`
	Matched   []string `json:"matched"`
	Provider  string   `json:"provider"`
	LiveModel bool     `json:"live_model"`
	// Elapsed is measured around the call. A model cannot set it.
	Elapsed time.Duration `json:"-"`
}

// CallError is a judgment that must not be punished. Elapsed is the time spent
// waiting, including a timeout.
type CallError struct {
	Provider  string
	LiveModel bool
	Elapsed   time.Duration
	Err       error
}

func (e *CallError) Error() string {
	msg := ""
	if e.Err != nil {
		msg = e.Err.Error()
	}
	return fmt.Sprintf("provider=%s live_model=%t elapsed_ms=%d: %s", e.Provider, e.LiveModel, e.Elapsed.Milliseconds(), msg)
}

func (e *CallError) Unwrap() error { return e.Err }

type Judge interface {
	Judge(ctx context.Context, in Request) (Result, error)
}

// Disabled is an unconfigured endpoint. Judge returns an error so callers skip punishment.
type Disabled struct{}

func (Disabled) Judge(context.Context, Request) (Result, error) {
	return Result{}, errors.New("模型接口未配置")
}

type Client struct {
	base    string
	key     string
	model   string
	timeout time.Duration
	http    *http.Client
	now     func() time.Time
}

func New(base, key, model string, timeout time.Duration) *Client {
	model = strings.TrimSpace(model)
	if model == "" {
		model = DefaultModel
	}
	if timeout <= 0 || timeout > MaxTimeoutMS*time.Millisecond {
		timeout = DefaultTimeoutMS * time.Millisecond
	}
	return &Client{
		base: strings.TrimRight(base, "/"), key: key, model: model, timeout: timeout,
		http: &http.Client{Timeout: timeout + 200*time.Millisecond}, now: time.Now,
	}
}

func (c *Client) Configured() bool {
	return c != nil && strings.TrimSpace(c.base) != "" && c.model != ""
}

// Defaults 供平台管理后台读取运行参数。
func (c *Client) Defaults() (string, int) {
	return c.model, int(c.timeout.Milliseconds())
}

func (c *Client) Judge(ctx context.Context, in Request) (Result, error) {
	start := c.now()
	res, err := c.judge(ctx, in)
	elapsed := c.now().Sub(start)
	if err != nil {
		return Result{}, annotate(err, elapsed)
	}
	res.Elapsed = elapsed
	if res.Provider == LocalProvider && res.LiveModel {
		return Result{}, &CallError{
			Provider: res.Provider, LiveModel: true, Elapsed: elapsed,
			Err: errors.New("本地 stub 不能声称是线上模型"),
		}
	}
	return res, nil
}

func (c *Client) judge(ctx context.Context, in Request) (Result, error) {
	if c.base == "" {
		return Result{}, errors.New("模型接口未配置")
	}
	if strings.TrimSpace(in.Text) == "" {
		return Result{}, errors.New("没有可判断的文本")
	}
	if in.Model == "" {
		in.Model = c.model
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/judge", bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("模型接口不可用: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}, fmt.Errorf("模型接口不可用: %w", err)
	}
	var out Result
	if resp.StatusCode != http.StatusOK {
		_ = json.Unmarshal(raw, &out)
		return Result{}, &CallError{
			Provider: out.Provider, LiveModel: out.LiveModel,
			Err: fmt.Errorf("模型接口返回 %d", resp.StatusCode),
		}
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Result{}, fmt.Errorf("模型接口响应无法解析: %w", err)
	}
	if !out.OK || out.Action == "" {
		return Result{}, &CallError{
			Provider: out.Provider, LiveModel: out.LiveModel,
			Err: errors.New("模型接口没有给出可用结论"),
		}
	}
	// 提示词只能返回匹配结论，处罚由本群保存的规则决定。
	if len(in.Policy.Prompts) > 0 && out.Action != "allow" && out.Action != "none" && out.Action != "no_action" {
		matched := false
		for _, p := range in.Policy.Prompts {
			if p.ID != "" && slices.Contains(out.Matched, p.ID) {
				matched = true
				break
			}
		}
		if !out.LiveModel || !matched {
			return Result{}, &CallError{Provider: out.Provider, LiveModel: out.LiveModel, Err: errors.New("提示词判断缺少有效的规则编号或在线模型标识")}
		}
		if out.Action == "violation" || out.Action == "ban" {
			return out, nil
		}
	}
	switch out.Action {
	case "allow", "none", "no_action", "delete", "mute", "kick":
		return out, nil
	default:
		return Result{}, &CallError{
			Provider: out.Provider, LiveModel: out.LiveModel,
			Err: fmt.Errorf("模型接口给出未知动作 %q", out.Action),
		}
	}
}

func annotate(err error, elapsed time.Duration) error {
	var ce *CallError
	if errors.As(err, &ce) {
		ce.Elapsed = elapsed
		return ce
	}
	return &CallError{Elapsed: elapsed, Err: err}
}

var _ Judge = (*Client)(nil)
var _ Judge = Disabled{}
