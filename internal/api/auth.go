package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// The token of a paired PC (SPEC-gui §18.3.1, §6.5).

const (
	failWindow    = 5 * time.Minute
	failsForDelay = 5
	failDelay     = 2 * time.Second
	maxRequests   = 4 // of one PC at once
)

// tokenAuth finds the PC a token belongs to. After 5 wrong tokens in 5 minutes every further one waits.
type tokenAuth struct {
	clk   clock.Clock
	load  func() (*secrets.File, error)
	sleep func(context.Context, time.Duration) error

	turn  chan struct{} // one wrong token at a time: parallel attempts cannot avoid the delay
	mu    sync.Mutex
	fails []time.Time
}

func newTokenAuth(clk clock.Clock, load func() (*secrets.File, error)) *tokenAuth {
	return &tokenAuth{clk: clk, load: load, sleep: sleepCtx, turn: make(chan struct{}, 1)}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// check returns the name of the PC, "" for a token of nobody.
func (a *tokenAuth) check(ctx context.Context, token string) (string, error) {
	f, err := a.load()
	if err != nil {
		return "", err
	}
	if name, ok := f.PC(token); ok {
		return name, nil
	}
	select {
	case a.turn <- struct{}{}:
		defer func() { <-a.turn }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if a.failed() > failsForDelay {
		return "", a.sleep(ctx, failDelay)
	}
	return "", nil
}

// failed counts one more failure and returns their number within the last 5 minutes.
func (a *tokenAuth) failed() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.clk.Now()
	for len(a.fails) > 0 && a.fails[0].Before(now.Add(-failWindow)) {
		a.fails = a.fails[1:]
	}
	a.fails = append(a.fails, now)
	return len(a.fails)
}

// slots let every PC have at most maxRequests requests at once.
type slots struct {
	mu sync.Mutex
	of map[string]chan struct{}
}

func newSlots() *slots { return &slots{of: map[string]chan struct{}{}} }

func (s *slots) pc(name string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.of[name] == nil {
		s.of[name] = make(chan struct{}, maxRequests)
	}
	return s.of[name]
}

type pcKey struct{}

// pcOf is the PC a request comes from.
func pcOf(r *http.Request) string {
	name, _ := r.Context().Value(pcKey{}).(string)
	return name
}

// actorOf is the actor_id of what the user does (I13).
func actorOf(r *http.Request) string { return "pc:" + pcOf(r) }
