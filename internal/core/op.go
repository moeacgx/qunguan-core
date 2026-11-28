package core

import (
	"context"
	"net/http"
	"sync"
	"time"

	"qunguan/internal/config"
	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// OpError is a refusal the web layer can show. It is not a successful moderation action.
type OpError struct {
	Status int
	Msg    string
}

func (e *OpError) Error() string { return e.Msg }

func denied(msg string) error  { return &OpError{Status: http.StatusForbidden, Msg: msg} }
func bad(msg string) error     { return &OpError{Status: http.StatusBadRequest, Msg: msg} }
func missing(msg string) error { return &OpError{Status: http.StatusNotFound, Msg: msg} }
func unauth(msg string) error  { return &OpError{Status: http.StatusUnauthorized, Msg: msg} }

type Service struct {
	store         *store.Store
	tg            tg.API
	jev           jev.Judge
	owner         int64
	bot           tg.User
	publicBase    string
	token         string
	localFixture  bool
	simSignURL    string
	simSignSecret string
	fixtures      []config.Fixture

	muteMu sync.Mutex
	mu     sync.Mutex
	joins  map[string]time.Time
	http   *http.Client
}

type Options struct {
	Token         string
	OwnerID       int64
	PublicBase    string
	LocalFixture  bool
	SimSignURL    string
	SimSignSecret string
	Fixtures      []config.Fixture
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

func newWithBot(st *store.Store, api tg.API, judge jev.Judge, me tg.User, opt Options) *Service {
	if judge == nil {
		judge = jev.Disabled{}
	}
	return &Service{
		store: st, tg: api, jev: judge, owner: opt.OwnerID, bot: me,
		publicBase: opt.PublicBase, token: opt.Token, localFixture: opt.LocalFixture,
		simSignURL: opt.SimSignURL, simSignSecret: opt.SimSignSecret, fixtures: opt.Fixtures,
		joins: map[string]time.Time{},
		http:  &http.Client{Timeout: 5 * time.Second},
	}
}
