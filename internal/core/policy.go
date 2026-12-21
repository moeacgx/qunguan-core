package core

import (
	"net/http"

	"qunguan/internal/model"
)

// Codes of the penalties / join-request baseline errors. They let a page tell a
// missing snapshot (428) from a lost race (409) without parsing the message.
const (
	CodePenaltiesBaselineRequired   = "penalties_baseline_required"
	CodePenaltiesConflict           = "penalties_conflict"
	CodeJoinRequestBaselineRequired = "join_request_baseline_required"
	CodeJoinRequestConflict         = "join_request_conflict"
	CodeBotMissingInviteUsers       = "bot_missing_invite_users"
)

func penaltiesBaselineRequired() error {
	return &OpError{
		Status: http.StatusPreconditionRequired, Code: CodePenaltiesBaselineRequired,
		Msg: "修改处罚需要带上读取时这些键的原值（expected_penalties，原来没有该键传 null），请重新读取后再保存",
	}
}

func penaltiesConflict() error {
	return &OpError{
		Status: http.StatusConflict, Code: CodePenaltiesConflict,
		Msg: "处罚设置已在别处被修改，本次保存没有写入任何内容。请重新读取后再改",
	}
}

func missingInviteUsers() error {
	return &OpError{
		Status: http.StatusConflict, Code: CodeBotMissingInviteUsers,
		Msg: "机器人不是管理员或没有「邀请用户」权限，不能审核入群申请。请先给机器人这项权限",
	}
}

func joinRequestBaselineRequired() error {
	return &OpError{
		Status: http.StatusPreconditionRequired, Code: CodeJoinRequestBaselineRequired,
		Msg: "修改入群申请审核需要带上读取时的完整设置（expected_join_request_screening），请重新读取后再保存",
	}
}

func joinRequestConflict() error {
	return &OpError{
		Status: http.StatusConflict, Code: CodeJoinRequestConflict,
		Msg: "入群申请审核设置已在别处被修改，本次保存没有写入任何内容。请重新读取后再改",
	}
}

// JoinRequestScreeningPatch carries only the fields the caller changed.
type JoinRequestScreeningPatch struct {
	NicknameDirectOnly *bool `json:"nickname_direct_only"`
	BioDirectOnly      *bool `json:"bio_direct_only"`
	Enabled            *bool `json:"enabled"`
	CheckNickname      *bool `json:"check_nickname"`
	CheckBio           *bool `json:"check_bio"`
}

func (p JoinRequestScreeningPatch) empty() bool {
	return p.Enabled == nil && p.CheckNickname == nil && p.CheckBio == nil && p.NicknameDirectOnly == nil && p.BioDirectOnly == nil
}

// PolicyPatch is the penalties / join-request part of a settings or global
// defaults write. Both parts are merged into what is stored, inside the store
// lock, and each is only written together with the snapshot it was based on.
type PolicyPatch struct {
	// Penalties merges key by key. A nil value clears that key (back to the
	// earlier behaviour); keys not mentioned are untouched.
	Penalties map[string]*model.Penalty
	// ExpectedPenalties must contain every key of Penalties: the stored value when
	// the caller read it, or nil when the key was missing then.
	ExpectedPenalties map[string]*model.Penalty
	// JoinRequestScreening merges field by field.
	JoinRequestScreening *JoinRequestScreeningPatch
	// ExpectedJoinRequestScreening is the full stored value the caller read. It is
	// required whenever JoinRequestScreening changes something.
	ExpectedJoinRequestScreening *model.JoinRequestScreening
}

func (p PolicyPatch) touchesPolicy() bool {
	return len(p.Penalties) > 0 || (p.JoinRequestScreening != nil && !p.JoinRequestScreening.empty())
}

// enablesScreening reports an explicit turn-on of join-request screening.
func (p PolicyPatch) enablesScreening() bool {
	return p.JoinRequestScreening != nil && p.JoinRequestScreening.Enabled != nil && *p.JoinRequestScreening.Enabled
}

// ValidatePenalty checks one penalties value and returns its stored form.
// A mute duration of 0 means permanent. Kick and ban also store 0 because
// they do not have a mute duration.
func ValidatePenalty(p model.Penalty) (model.Penalty, error) {
	switch p.Action {
	case model.PenaltyMute:
		if p.MuteMinutes < 0 || p.MuteMinutes > model.MaxMuteMinutes {
			return model.Penalty{}, bad("禁言时长需在 0 到 40000 分钟，0 表示永久")
		}
		return p, nil
	case model.PenaltyKick, model.PenaltyBan:
		if p.MuteMinutes != 0 {
			return model.Penalty{}, bad("只有禁言可以设置时长，踢出和封禁请不要提交 mute_minutes")
		}
		return p, nil
	default:
		return model.Penalty{}, bad("处罚动作只能是 mute、kick 或 ban")
	}
}

// mergePenalties applies patch onto cur and returns the merged copy. Snapshot
// comparison comes first (missing -> 428, different -> 409), then validation;
// on any error nothing is merged.
func mergePenalties(cur map[string]model.Penalty, patch, expected map[string]*model.Penalty) (map[string]model.Penalty, error) {
	if len(patch) == 0 {
		return cur, nil
	}
	for k := range patch {
		if !model.ValidPenaltyKind(k) {
			return nil, bad("未知的处罚类型 " + k)
		}
	}
	for k := range patch {
		if _, ok := expected[k]; !ok {
			return nil, penaltiesBaselineRequired()
		}
	}
	for k := range patch {
		want := expected[k]
		have, has := cur[k]
		if want == nil {
			if has {
				return nil, penaltiesConflict()
			}
			continue
		}
		if !has || have != *want {
			return nil, penaltiesConflict()
		}
	}
	out := model.ClonePenalties(cur)
	for k, v := range patch {
		if v == nil {
			delete(out, k)
			continue
		}
		clean, err := ValidatePenalty(*v)
		if err != nil {
			return nil, err
		}
		out[k] = clean
	}
	return out, nil
}

// ValidateJoinRequestScreening rejects a switched-on screening that checks nothing.
func ValidateJoinRequestScreening(s model.JoinRequestScreening) error {
	if s.Enabled && !s.CheckNickname && !s.CheckBio {
		return bad("开启入群申请审核时，至少选择检查昵称或简介之一")
	}
	return nil
}

// mergeJoinRequestScreening applies the submitted fields onto cur and validates
// the final value, not just the submitted fields.
func mergeJoinRequestScreening(cur model.JoinRequestScreening, patch *JoinRequestScreeningPatch, expected *model.JoinRequestScreening) (model.JoinRequestScreening, error) {
	if patch == nil || patch.empty() {
		return cur, nil
	}
	if expected == nil {
		return cur, joinRequestBaselineRequired()
	}
	if cur != *expected {
		return cur, joinRequestConflict()
	}
	next := cur
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}
	if patch.CheckNickname != nil {
		next.CheckNickname = *patch.CheckNickname
	}
	if patch.CheckBio != nil {
		next.CheckBio = *patch.CheckBio
	}
	if patch.NicknameDirectOnly != nil {
		next.NicknameDirectOnly = *patch.NicknameDirectOnly
	}
	if patch.BioDirectOnly != nil {
		next.BioDirectOnly = *patch.BioDirectOnly
	}
	if err := ValidateJoinRequestScreening(next); err != nil {
		return cur, err
	}
	return next, nil
}

// applyPolicy merges the policy part of a write into st. Snapshot checks of all
// parts run before anything is changed, so a refusal leaves st exactly as it was.
func applyPolicy(st *model.Settings, p PolicyPatch) error {
	pens, err := mergePenalties(st.Penalties, p.Penalties, p.ExpectedPenalties)
	if err != nil {
		return err
	}
	jrs, err := mergeJoinRequestScreening(st.JoinRequestScreening, p.JoinRequestScreening, p.ExpectedJoinRequestScreening)
	if err != nil {
		return err
	}
	st.Penalties = pens
	st.JoinRequestScreening = jrs
	return nil
}

// verdict is what the bot is about to do to one member or message.
type verdict struct {
	action  string // delete | mute | kick | ban
	minutes int    // mute only; 0 means the built-in default
}

func (v verdict) rank() int {
	switch v.action {
	case "ban":
		return 4
	case "kick":
		return 3
	case "mute":
		return 2
	case "delete":
		return 1
	default:
		return 0
	}
}

// stricter reports whether v is a heavier outcome than o. Between two mutes the
// longer one wins. Minutes are compared as the execution path will really use
// them (clampMuteMinutes): 0 is the built-in default of 60, not zero minutes,
// and anything above the cap counts as the cap.
func (v verdict) stricter(o verdict) bool {
	if v.rank() != o.rank() {
		return v.rank() > o.rank()
	}
	return v.action == "mute" && clampMuteMinutes(v.minutes) > clampMuteMinutes(o.minutes)
}

// penaltyKey maps a judgment job kind onto its penalties key.
func penaltyKey(kind string) string {
	if kind == "mute_decision" {
		return model.PenaltyMessage
	}
	return kind
}

// configuredPenalty is the group's explicit penalty for one detector module.
func configuredPenalty(st model.Settings, module string) (verdict, bool) {
	if module == "" {
		return verdict{}, false
	}
	p, ok := st.Penalties[penaltyKey(module)]
	if !ok {
		return verdict{}, false
	}
	return verdict{action: p.Action, minutes: p.MuteMinutes}, true
}

// verdictFor turns a model verdict about one detector module into what this group
// wants done. delete, mute and kick all mean "this violates"; when the group set an
// explicit penalty for the module, that penalty (action and length) is what happens,
// whichever of the three the model used. allow, unknown answers and a module with no
// configured penalty keep the model's literal verdict, so nothing changes for them.
func verdictFor(st model.Settings, module, action string) verdict {
	switch action {
	case "delete", "mute", "kick":
		if v, ok := configuredPenalty(st, module); ok {
			return v
		}
	}
	return verdict{action: action}
}
