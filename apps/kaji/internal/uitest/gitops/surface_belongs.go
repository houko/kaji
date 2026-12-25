//go:build !js

package gitops

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gitAnswers are the answers about a checkout that a slowGit keeps back or refuses.
var gitAnswers = []string{protocol.MsgCheckoutStatusResp, protocol.MsgCheckoutDiffResp, protocol.MsgCheckoutDiffSubscribeResp, protocol.MsgCheckoutCommitsResp, protocol.MsgCheckoutBranchesResp}

// slowGit is a line to a daemon that keeps its answers about checkouts back while it is held, or turns them into failures while it refuses.
type slowGit struct {
	url     string
	mu      sync.Mutex
	gate    chan struct{}
	refuses bool
}

func startSlowGit(t *testing.T, daemonURL string) *slowGit {
	t.Helper()
	h := &slowGit{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer app.CloseNow()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		daemon, _, err := websocket.Dial(ctx, daemonURL, nil)
		if err != nil {
			return
		}
		defer daemon.CloseNow()
		app.SetReadLimit(-1)
		daemon.SetReadLimit(-1)
		go func() {
			defer cancel()
			for {
				kind, data, err := app.Read(ctx)
				if err != nil || daemon.Write(ctx, kind, data) != nil {
					return
				}
			}
		}()
		for {
			kind, data, err := daemon.Read(ctx)
			if err != nil {
				return
			}
			var env protocol.Envelope
			var sm protocol.SessionMessage
			h.mu.Lock()
			gate, refuses := h.gate, h.refuses
			h.mu.Unlock()
			if gate == nil && !refuses || kind != websocket.MessageText || json.Unmarshal(data, &env) != nil || env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &sm) != nil || !slices.Contains(gitAnswers, sm.Type) {
				if app.Write(ctx, kind, data) != nil {
					return
				}
				continue
			}
			if refuses {
				env.Payload, _ = json.Marshal(protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: sm.RequestID, Error: "the disk is busy"})
				data, _ = json.Marshal(env)
			}
			if gate == nil {
				if app.Write(ctx, kind, data) != nil {
					return
				}
				continue
			}
			go func() {
				select {
				case <-gate:
					_ = app.Write(ctx, kind, data)
				case <-ctx.Done():
				}
			}()
		}
	}))
	t.Cleanup(srv.Close)
	h.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	return h
}

// hold keeps the answers back from now on, and answer lets them through, as failures when refuses is set.
func (h *slowGit) hold() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gate = make(chan struct{})
}

func (h *slowGit) answer(refuses bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refuses = refuses
	if h.gate != nil {
		close(h.gate)
		h.gate = nil
	}
}

// GitSurfaceBelongsToWorkspace covers going from one worktree of a repository to another on a computer that takes its time: the changes and the branch of the worktree left are gone at once, so nothing can be discarded or switched by mistake, and what could not be read says so with another try instead of that there is nothing.
func GitSurfaceBelongsToWorkspace(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	repo := filepath.Join(t.TempDir(), "acme-shop")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(dir, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture.RunGitT(t, repo, "init", "-q", "-b", "main")
	write(repo, "# Acme Shop\n")
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-q", "-m", "chore: start the shop")
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "acme-shop"})
	if err != nil {
		t.Fatal(err)
	}
	open := func(title, branch string) protocol.Workspace {
		t.Helper()
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Title: title, CreateWorktree: true, BranchName: branch})
		if err != nil {
			t.Fatal(err)
		}
		write(resp.Workspace.Cwd, "# Acme Shop\n\n"+title+"\n")
		return resp.Workspace
	}
	search, cart := open("Search page", "feat/search"), open("Cart totals", "feat/cart")

	host := startSlowGit(t, d.WSURL())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: host.url, AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	const file, branch = "id:diff-file-README.md", "id:btn-branch-switcher"
	goTo := func(ws protocol.Workspace, pane string) {
		t.Helper()
		fixture.RevealRow(app, ws.ID)
		app.Press("id:ws-row-" + ws.ID)
		app.WaitFor("id:workspace-surface", 5*time.Second)
		fixture.ShowDocument(app, pane)
	}
	goTo(search, "diff")
	app.WaitFor(file, 10*time.Second)
	app.WaitFor(branch+" >> text:feat/search", 5*time.Second)

	// 1. Nothing of the first worktree is left while the second is being read.
	host.hold()
	goTo(cart, "diff")
	app.WaitFor("id:diff-loading", 5*time.Second)
	if app.Exists(file) {
		t.Fatal("the changes of the worktree left are still there")
	}
	if app.Exists(branch + " >> text:feat/search") {
		t.Fatal("the branch of the worktree left is still there")
	}
	app.Settle()
	app.Screenshot("git-surface/loading")
	host.answer(false)
	app.WaitFor(file, 10*time.Second)
	app.WaitFor(branch+" >> text:feat/cart", 5*time.Second)

	// 2. What could not be read is not reported as nothing.
	host.answer(true)
	goTo(search, "diff")
	app.WaitFor("id:diff-empty >> text:Couldn't read the changes: the disk is busy", 5*time.Second)
	if app.Exists("text:Working tree clean") {
		t.Fatal("changes that could not be read count as none")
	}
	app.Settle()
	app.Screenshot("git-surface/changes-failed")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:git-commits-failed", 5*time.Second)
	app.Settle()
	app.Screenshot("git-surface/commits-failed")

	// 3. Another try reads it.
	host.answer(false)
	app.Press("id:git-commits-retry")
	app.WaitFor("id:git-commit-graph >> text:chore: start the shop", 10*time.Second)
	fixture.ShowDocument(app, "diff")
	if app.Exists("id:diff-retry") {
		app.Press("id:diff-retry")
	}
	app.WaitFor(file, 10*time.Second)
}
