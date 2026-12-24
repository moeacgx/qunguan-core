package core

import (
	"context"
	"net/http"
	"sync"
	"time"

	"qunguan/internal/config"
	"qunguan/internal/deleted"
	"qunguan/internal/jev"
	"qunguan/internal/owner"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// OpError is a refusal the web layer can show. It is not a successful moderation action.
type OpError struct {
	Status int
	Msg    string
	// Code is a stable machine-readable reason for callers that must react to
	// it (for example the web page re-reading after a rules conflict).
	Code string
}

func (e *OpError) Error() string { return e.Msg }

func denied(msg string) error  { return &OpError{Status: http.StatusForbidden, Msg: msg} }
func bad(msg string) error     { return &OpError{Status: http.StatusBadRequest, Msg: msg} }
func missing(msg string) error { return &OpError{Status: http.StatusNotFound, Msg: msg} }
func unauth(msg string) error  { return &OpError{Status: http.StatusUnauthorized, Msg: msg} }

// Codes of the precondition errors below.
const (
	CodeRulesBaselineRequired = "rules_baseline_required"
	CodeRulesConflict         = "rules_conflict"
)

// baselineRequired: a rules write that carries no snapshot of the rules it was based on.
func baselineRequired() error {
	return &OpError{
		Status: http.StatusPreconditionRequired, Code: CodeRulesBaselineRequired,
		Msg: "保存规则需要带上读取时的规则快照（expected_moderation_rules），请重新读取后再保存",
	}
}

// rulesConflict: the stored rules differ from the snapshot the caller based its change on.
func rulesConflict() error {
	return &OpError{
		Status: http.StatusConflict, Code: CodeRulesConflict,
		Msg: "规则已在别处被修改（例如 Telegram 私聊），本次保存没有写入任何内容。请重新读取后再改",
	}
}

type Service struct {
	cloneMu        sync.Mutex
	cloneDrafts    map[cloneOwner]*cloneDraft
	deletedReader  *deleted.Reader
	reviewMu       sync.Mutex
	memberReviews  map[string]memberReview
	securityMu     sync.Mutex
	challenges     map[string]platformChallenge
	factorAttempts map[string]factorAttempt
	approvals      map[string]approval
	revivalMu      sync.Mutex
	games          map[string]*revivalGame
	pages          sync.Map
	menuLocks      [64]sync.Mutex
	store          *store.Store
	tg             tg.API
	jev            jev.Judge
	jevMu          sync.RWMutex
	jevRevision    uint64
	owner          int64
	bot            tg.User
	botMu          sync.RWMutex
	publicBase     string
	miniBase       string
	turnstile      turnstileService
	token          string
	localFixture   bool
	simSignURL     string
	simSignSecret  string
	fixtures       []config.Fixture

	muteMu            sync.Mutex
	deletionMu        sync.Mutex
	rateLimitMu       sync.Mutex
	rateLimit         map[rateLimitKey]*rateLimitState
	memberMsgMu       sync.Mutex
	memberMsgs        map[memberMessageKey][]trackedMemberMessage
	memberMsgPruned   time.Time
	maintenanceMu     sync.Mutex
	groupPermissionMu sync.Mutex
	mu                sync.Mutex
	joins             map[string]time.Time
	// jrSeen remembers join requests already handled (guarded by mu), so a repeated
	// update of the same request does nothing twice. Created on first use.
	jrSeen       map[string]time.Time
	http         *http.Client
	ownerAuth    *owner.Auth
	tokenManager *owner.TokenManager
	tokenMu      sync.Mutex
	activation   *owner.ActivationManager

	// Lifecycle management
	appCtx context.Context // Application-level context (not HTTP request context)

	// Polling management
	pollCancel context.CancelFunc
	pollDone   chan struct{}
	pollOffset int64
	pollMu     sync.Mutex

	// Expire management
	verifySweepMu sync.Mutex
	expireCtx     context.Context
	expireCancel  context.CancelFunc
	expireMu      sync.Mutex
}

type Options struct {
	TelegramAPIID   int
	TelegramAPIHash string
	Token           string
	OwnerID         int64
	PublicBase      string
	MiniBase        string
	LocalFixture    bool
	SimSignURL      string
	SimSignSecret   string
	Fixtures        []config.Fixture
	APIBase         string          // For token validation
	AppContext      context.Context // Application lifecycle context

	TurnstileMasterKey string
}

func (s *Service) botIdentity() tg.User {
	s.botMu.RLock()
	defer s.botMu.RUnlock()
	return s.bot
}

func (s *Service) setBotIdentity(bot tg.User) {
	s.botMu.Lock()
	s.bot = bot
	s.botMu.Unlock()
}

func (s *Service) ChatAvatar(ctx context.Context, userID, chatID int64) ([]byte, error) {
	if _, err := s.ChatDetail(ctx, userID, chatID); err != nil {
		return nil, err
	}
	api, ok := s.tg.(tg.ChatAvatarAPI)
	if !ok {
		return nil, missing("群聊头像暂不可用")
	}
	return api.GetChatAvatar(ctx, chatID)
}

func New(st *store.Store, api tg.API, judge jev.Judge, opt Options) (*Service, error) {
	if judge == nil {
		judge = jev.Disabled{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	me, err := api.GetMe(ctx)
	if err != nil {
		return nil, err
	}
	return newWithBot(st, api, judge, me, opt), nil
}

// NewNoToken creates a service without validating token (bootstrap mode)
func NewNoToken(st *store.Store, api tg.API, judge jev.Judge, opt Options) (*Service, error) {
	if judge == nil {
		judge = jev.Disabled{}
	}
	// Use dummy bot info, will be replaced when token is set
	dummyBot := tg.User{
		ID:        0,
		Username:  "uninitialized",
		FirstName: "Bot",
		IsBot:     true,
	}
	return newWithBot(st, api, judge, dummyBot, opt), nil
}

func newWithBot(st *store.Store, api tg.API, judge jev.Judge, me tg.User, opt Options) *Service {
	if judge == nil {
		judge = jev.Disabled{}
	}

	// Initialize owner auth
	creds := st.OwnerCredentials()
	ownerAuth := owner.New(creds)

	// Initialize token manager
	tokenManager := owner.NewTokenManager(opt.Token, opt.APIBase)
	if tokenState := st.BotTokenState(); tokenState != nil {
		tokenManager.RestoreState(*tokenState)
	} else {
		// Initialize with current token
		tokenManager.RestoreState(owner.TokenState{
			Token:       opt.Token,
			BotID:       me.ID,
			BotUsername: me.Username,
		})
	}

	// Initialize activation manager
	activationState := st.ActivationState()
	activationMgr := owner.NewActivationManager(activationState)

	// Use provided AppContext or create a background one
	appCtx := opt.AppContext
	if appCtx == nil {
		appCtx = context.Background()
	}

	// Persisted JEV config (saved by the owner) wins over the env-provided judge,
	// the same way persisted token state wins over the env token.
	if jc := st.JEVConfig(); jc != nil && jc.Configured && jc.BaseURL != "" && jc.Key != "" {
		if target, err := normalizeJEVTarget(jc.BaseURL, jc.Model, jc.Timeout); err == nil {
			judge = jev.New(target.baseURL, jc.Key, target.model, time.Duration(target.timeoutMS)*time.Millisecond)
		}
	}

	svc := &Service{
		deletedReader: deleted.New(opt.TelegramAPIID, opt.TelegramAPIHash),
		memberReviews: make(map[string]memberReview),
		store:         st, tg: api, jev: judge, owner: opt.OwnerID, bot: me,
		publicBase: opt.PublicBase, miniBase: opt.MiniBase, token: opt.Token, localFixture: opt.LocalFixture,
		turnstile:  newTurnstile(opt.TurnstileMasterKey),
		simSignURL: opt.SimSignURL, simSignSecret: opt.SimSignSecret, fixtures: opt.Fixtures,
		joins:        map[string]time.Time{},
		http:         &http.Client{Timeout: 5 * time.Second},
		ownerAuth:    ownerAuth,
		tokenManager: tokenManager,
		activation:   activationMgr,
		appCtx:       appCtx,
	}
	svc.pauseUnavailableTurnstile()
	return svc
}
