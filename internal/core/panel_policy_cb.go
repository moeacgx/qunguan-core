package core

import (
	"context"
	"strings"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// policyWrite is the single seam through which the private panel saves penalties and
// join-request screening. It is exactly the call the web page makes: PatchSettings with
// the same Policy patch and expected values, so the live settings permission check, the
// invite-permission check and the expected-value comparison inside the store lock are
// the backend's, not a copy.
func (s *Service) policyWrite(ctx context.Context, actor, chatID int64, p PolicyPatch) (model.Settings, error) {
	return s.PatchSettings(ctx, actor, chatID, SettingsPatch{Policy: p})
}

// policyTarget binds a write to the page the person is looking at: their own private
// panel, that very message, and the group it currently shows. A button from an older
// page, another message or another group writes nothing.
func (s *Service) policyTarget(q *tg.CallbackQuery, privateID int64, mid int, chatID int64) error {
	p, ok := s.store.Panel(q.From.ID)
	if !ok || p.PrivateChatID != privateID || p.MessageID != mid || p.SelectedChat != chatID {
		return bad("这个按钮已过期，请回到列表重新选择群组")
	}
	return nil
}

// manageView is a live check that the actor still manages this group (not read-only).
func (s *Service) manageView(ctx context.Context, uid, chatID int64) (Access, error) {
	acc, err := s.Access(ctx, uid, chatID, "view")
	if err != nil {
		return Access{}, err
	}
	if acc.ReadOnly || !acc.Member.IsManager() {
		return Access{}, denied("你已没有该聊天的管理权限")
	}
	if acc.Chat.IsChannel() {
		return Access{}, denied("频道没有这项群功能")
	}
	return acc, nil
}

func (s *Service) drawPenaltyKind(ctx context.Context, uid, privateID int64, mid int, chatID int64, kind string) error {
	if _, err := s.manageView(ctx, uid, chatID); err != nil {
		return err
	}
	st := s.store.Settings(chatID)
	text, kb := renderPenaltyKind("<b>"+penaltyLabels[kind]+" · 处罚</b>", itoa(chatID), kind, st)
	s.present(ctx, uid, privateID, mid, text, kb, chatID)
	return nil
}

// cbPenalty handles pa:<chat>:<kind>:<new>:<exp>. new=v only opens the kind page.
func (s *Service) cbPenalty(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	f := strings.Split(rest, ":")
	if len(f) != 4 {
		return bad("按钮无效")
	}
	chatID, err := parseChatID(f[0])
	if err != nil {
		return bad("聊天无效")
	}
	kind := f[1]
	if !model.ValidPenaltyKind(kind) {
		return bad("按钮无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	quick := strings.HasPrefix(q.Data, "vp:")
	if quick && (kind != model.PenaltyVerifyFailure || (f[2] != "m10" && f[2] != "k")) {
		return bad("按钮无效")
	}
	if f[2] == "v" {
		return s.drawPenaltyKind(ctx, q.From.ID, privateID, mid, chatID, kind)
	}
	next, ok := parsePenaltyCode(f[2])
	if !ok {
		return bad("按钮无效")
	}
	want, ok := parsePenaltyCode(f[3])
	if !ok {
		return bad("按钮无效")
	}
	_, werr := s.policyWrite(ctx, q.From.ID, chatID, PolicyPatch{
		Penalties:         map[string]*model.Penalty{kind: next},
		ExpectedPenalties: map[string]*model.Penalty{kind: want},
	})
	var redrawErr error
	if quick {
		redrawErr = s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "verify")
	} else {
		redrawErr = s.drawPenaltyKind(ctx, q.From.ID, privateID, mid, chatID, kind)
	}
	if werr != nil {
		return werr
	}
	return redrawErr
}

func parseJoinCode(c string) (model.JoinRequestScreening, bool) {
	if len(c) != 3 {
		return model.JoinRequestScreening{}, false
	}
	for i := 0; i < 3; i++ {
		if c[i] != '0' && c[i] != '1' {
			return model.JoinRequestScreening{}, false
		}
	}
	return model.JoinRequestScreening{Enabled: c[0] == '1', CheckNickname: c[1] == '1', CheckBio: c[2] == '1'}, true
}

// cbJoinRequest handles jr:<chat>:<field>:<new>:<exp>. The bot never touches an
// individual request from the panel; this only changes the screening switches.
func (s *Service) cbJoinRequest(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	f := strings.Split(rest, ":")
	if len(f) != 4 {
		return bad("按钮无效")
	}
	chatID, err := parseChatID(f[0])
	if err != nil {
		return bad("聊天无效")
	}
	if f[2] != "0" && f[2] != "1" {
		return bad("按钮无效")
	}
	want, ok := parseJoinCode(f[3])
	if !ok {
		return bad("按钮无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	on := f[2] == "1"
	patch := JoinRequestScreeningPatch{}
	switch f[1] {
	case "en":
		patch.Enabled = &on
	case "nk":
		patch.CheckNickname = &on
	case "bio":
		patch.CheckBio = &on
	default:
		return bad("按钮无效")
	}
	_, werr := s.policyWrite(ctx, q.From.ID, chatID, PolicyPatch{
		JoinRequestScreening:         &patch,
		ExpectedJoinRequestScreening: &want,
	})
	if derr := s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "joinreq"); werr == nil {
		return derr
	}
	return werr
}
