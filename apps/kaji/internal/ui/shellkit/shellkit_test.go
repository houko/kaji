//go:build !js && !windows

package shellkit

import (
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// goroutine names the goroutine it runs on.
func goroutine() string {
	b := make([]byte, 64)
	return strings.Fields(string(b[:runtime.Stack(b, false)]))[1]
}

// TestTheRepositorySearchReadsTheStateOnTheAppsGoroutine covers a search that asked whether it is on from its timer, which development builds answer with a panic.
func TestTheRepositorySearchReadsTheStateOnTheAppsGoroutine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var (
		mu     sync.Mutex
		readBy = map[string]bool{}
		st     *state.AppState
		query  *core.Signal[string]
		repos  func() GitHubRepos
		owner  string
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		owner = goroutine()
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		query = core.NewSignal(cx, "")
		repos = SearchGitHubRepos(cx, st, query.Get, func() bool {
			mu.Lock()
			defer mu.Unlock()
			readBy[goroutine()] = true
			return true
		})
		return core.Text{ContentFunc: func() string {
			if repos().Loaded {
				return "answered"
			}
			return "asking"
		}}
	})
	app.WaitUntil(10*time.Second, func() bool { return st.Client() != nil })
	app.Post(func() { query.Set("moon") })
	app.WaitFor("text:answered", 30*time.Second)
	mu.Lock()
	defer mu.Unlock()
	if len(readBy) != 1 || !readBy[owner] {
		t.Fatalf("goroutines %v read the state, want only %s", readBy, owner)
	}
}
