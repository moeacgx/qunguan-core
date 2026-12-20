package core

import (
	"slices"
	"time"

	"qunguan/internal/model"
)

const (
	gameRace        = "race"
	gameFlight      = "flight"
	gameOrbit       = "orbit"
	arcadeProtocol  = 3
	arcadeVersion   = "2026.12"
	arcadeFPS       = 60
	arcadeCountdown = 1450 * time.Millisecond
	arcadeBatchSize = 2
)

type arcadeGameDefinition struct {
	Kind    string
	Name    string
	Version string
}

var arcadeCatalog = []arcadeGameDefinition{
	{Kind: gameRace, Name: "落日飞驰", Version: arcadeVersion},
	{Kind: gameFlight, Name: "云海穿梭", Version: arcadeVersion},
	{Kind: gameOrbit, Name: "星环对拍", Version: arcadeVersion},
}

func arcadeGame(kind string) (arcadeGameDefinition, bool) {
	for _, game := range arcadeCatalog {
		if game.Kind == kind {
			return game, true
		}
	}
	return arcadeGameDefinition{}, false
}

func arcadeName(kind string) string {
	if game, ok := arcadeGame(kind); ok {
		return game.Name
	}
	return kind
}

func arcadeKinds() []string {
	kinds := make([]string, 0, len(arcadeCatalog))
	for _, game := range arcadeCatalog {
		kinds = append(kinds, game.Kind)
	}
	return kinds
}

// 旧群没有选择记录，默认在全部已支持的游戏中分配。
func revivalPool(st model.Settings) []string {
	if len(st.RevivalGames) == 0 {
		return arcadeKinds()
	}
	return st.RevivalGames
}

func setRevivalGames(st *model.Settings, mode string, requested []string) error {
	if mode != "fixed" && mode != "random" && mode != "choice" {
		return bad("请选择有效的游戏分配方式。")
	}
	var pool []string
	for _, kind := range arcadeKinds() {
		if slices.Contains(requested, kind) {
			pool = append(pool, kind)
		}
	}
	if len(pool) == 0 || len(pool) != len(requested) {
		return bad("请选择至少一款有效游戏，每款只能选择一次。")
	}
	if mode == "fixed" && len(pool) != 1 {
		return bad("固定模式需选择一款游戏。")
	}
	st.RevivalMode, st.RevivalGames = mode, pool
	return nil
}

// 在同一份验证记录中优先分配没玩过的游戏。只选两款时，第三次避开上一局。
func drawRevivalGame(st model.Settings, v model.Verification, choice string) string {
	pool := revivalPool(st)
	if st.RevivalMode == "choice" {
		if slices.Contains(pool, choice) {
			return choice
		}
		return ""
	}
	return drawGame(pool, v.RecoveryGames[:v.RecoveryTries])
}

func drawGame(pool, history []string) string {
	var candidates []string
	for _, kind := range pool {
		if !slices.Contains(history, kind) {
			candidates = append(candidates, kind)
		}
	}
	if len(candidates) == 0 {
		for _, kind := range pool {
			if len(pool) == 1 || kind != history[len(history)-1] {
				candidates = append(candidates, kind)
			}
		}
	}
	return candidates[randInt(0, len(candidates)-1)]
}

// 飞行和赛车用绝对帧号。星环用距上一轮结束的帧数和带方向的毫弧度。
type arcadeStep struct {
	At     int `json:"at"`
	Target int `json:"target"`
	Window int `json:"window,omitempty"`
}

type revivalGame struct {
	joinVerification    bool
	owner               int64
	verification        string
	started             time.Time
	deadline            time.Time
	kind                string
	version             string
	goal                int
	mistakes            int
	steps               []arcadeStep
	revealed            int
	lastCheckpointFrame int
	lastCheckpointSteps []arcadeStep
	state               arcadeState
}

func newArcadeSteps(kind string, count int) []arcadeStep {
	steps := make([]arcadeStep, count)
	previous := 0
	for i := range steps {
		step := &steps[i]
		if kind == gameOrbit {
			step.Target = randInt(34, 54) * 100
			speed := randInt(185, 231) + i*5
			step.At = step.Target * arcadeFPS / (speed * 10)
			step.Window = randInt(14, 19)
			if randInt(0, 1) == 1 {
				step.Target = -step.Target
			}
			continue
		}
		step.At = 161
		if i > 0 {
			step.At = steps[i-1].At + randInt(125, 148)
		}
		if kind == gameRace {
			// 三条车道中去掉上一条，第一道门也要求主动换道。
			step.Target = randInt(-1, 0)
			if step.Target >= previous {
				step.Target++
			}
		} else if i%2 == 0 {
			step.Target = randInt(109, 154)
		} else {
			step.Target = randInt(251, 305)
		}
		previous = step.Target
	}
	return steps
}

func newArcadeRound(kind string) (*revivalGame, error) {
	definition, ok := arcadeGame(kind)
	if !ok {
		return nil, bad("游戏设置无效，请联系管理员。")
	}
	goal := randInt(5, 6)
	mistakes := randInt(2, 3)
	steps := newArcadeSteps(kind, goal+mistakes-1)
	return &revivalGame{
		kind: kind, version: definition.Version, goal: goal, mistakes: mistakes,
		steps: steps, revealed: min(arcadeBatchSize, len(steps)), state: arcadeState{height: 211},
	}, nil
}

func (g *revivalGame) challengePayload(steps []arcadeStep) map[string]any {
	return map[string]any{
		"protocol":    arcadeProtocol,
		"version":     g.version,
		"goal":        g.goal,
		"mistakes":    g.mistakes,
		"total_steps": len(g.steps),
		"revealed":    g.revealed,
		"steps":       steps,
	}
}

func (g *revivalGame) nextSteps() ([]arcadeStep, bool) {
	if g.revealed >= len(g.steps) {
		return nil, false
	}
	start := g.revealed
	end := min(start+arcadeBatchSize, len(g.steps))
	g.revealed = end
	return slices.Clone(g.steps[start:end]), true
}

type arcadeState struct {
	frame, index, score        int
	lane, lastRing             int
	steering, height, velocity float64
	lifting                    bool
}

func (p *arcadeState) ended(goal, mistakes int) bool {
	return p.score >= goal || p.index-p.score >= mistakes
}

// 服务端按固定帧重放触控，客户端只提交操作。第 2 个目标后锁定前半段，才下发后续目标。
func (g *revivalGame) advance(now time.Time, frame int, moves [][2]int, checkpoint bool) bool {
	p := g.state
	if frame <= p.frame || frame > arcadeFPS*35 || len(moves) > 256 {
		return false
	}
	elapsed := now.Sub(g.started)
	if !now.Before(g.deadline) {
		return false
	}
	played := time.Duration(frame)*time.Second/arcadeFPS + arcadeCountdown
	if elapsed+100*time.Millisecond < played || elapsed-played > 12*time.Second {
		return false
	}
	for p.frame < frame {
		if p.ended(g.goal, g.mistakes) || (checkpoint && p.index == g.revealed) || p.index >= len(g.steps) {
			return false
		}
		p.frame++
		tap := false
		for len(moves) > 0 && moves[0][0] == p.frame {
			action := moves[0][1]
			moves = moves[1:]
			if action != -1 && action != 1 {
				return false
			}
			switch g.kind {
			case gameRace:
				p.lane = min(1, max(-1, p.lane+action))
			case gameFlight:
				p.lifting = action == 1
			case gameOrbit:
				if tap || action != 1 {
					return false
				}
				tap = true
			}
		}
		step := g.steps[p.index]
		hit := false
		switch g.kind {
		case gameRace:
			p.steering += (float64(p.lane) - p.steering) * 0.195
			if p.frame < step.At {
				continue
			}
			delta := float64(step.Target) - p.steering
			hit = delta > -0.47 && delta < 0.47
		case gameFlight:
			speed := 113.0
			if p.lifting {
				speed = -156
			}
			p.velocity += (speed - p.velocity) * 0.154
			p.height += p.velocity / arcadeFPS
			if p.height < 48 {
				p.height = 48
			}
			if p.height > 368 {
				p.height = 368
			}
			if p.frame < step.At {
				continue
			}
			delta := float64(step.Target) - p.height
			hit = delta > -53 && delta < 53
		case gameOrbit:
			offset := p.frame - p.lastRing - step.At
			if !tap && offset <= step.Window {
				continue
			}
			hit = tap && offset >= -step.Window && offset <= step.Window
			p.lastRing = p.frame
		default:
			return false
		}
		p.index++
		if hit {
			p.score++
		}
	}
	if len(moves) != 0 {
		return false
	}
	if checkpoint {
		if p.frame != frame || p.index != g.revealed {
			return false
		}
		g.state = p
		return true
	}
	return p.frame == frame && p.score >= g.goal
}
