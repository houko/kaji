//go:build !js

package site

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func shotsBoot(d *server.Daemon) state.BootOptions {
	return state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true}
}

// The sample project's files before and after the scripted turn.
const routerBefore = `package api

import "net/http"

// Router serves the public API.
func Router() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/products", listProducts)
	mux.HandleFunc("POST /v1/orders", createOrder)
	return mux
}
`

const routerAfter = `package api

import (
	"net/http"
	"time"
)

// Router serves the public API.
func Router() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/products", listProducts)
	mux.HandleFunc("POST /v1/orders", createOrder)
	return NewLimiter(60, time.Minute).Wrap(mux)
}
`

const limiter = `package api

import (
	"net/http"
	"sync"
	"time"
)

// Limiter counts the requests of each API key.
type Limiter struct {
	mu     sync.Mutex
	seen   map[string]*window
	max    int
	period time.Duration
}

type window struct {
	start time.Time
	count int
}

func NewLimiter(max int, period time.Duration) *Limiter {
	return &Limiter{seen: map[string]*window{}, max: max, period: period}
}

func (l *Limiter) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(r.Header.Get("X-API-Key")) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}
`

const limiterTest = `package api

import "testing"

func TestLimit(t *testing.T)    {}
func TestReset(t *testing.T)    {}
func TestTwoKeys(t *testing.T)  {}
`
