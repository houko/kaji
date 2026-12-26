//go:build !js && !windows

package modals

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// slowWorkspaceRig is the new workspace dialog over an open workspace, on a host whose git takes as long for a worktree as the test wants.
type slowWorkspaceRig struct {
	*nsgotest.App
	st *state.AppState
	// repo is where the worktree comes from, and gate the file its creation waits for.
	repo, gate string
	// launch is what the worktree's creation starts, "" for a chat.
	launch string
}

func startSlowWorkspace(t *testing.T, idiom core.Idiom) *slowWorkspaceRig {
	t.Helper()
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	r := &slowWorkspaceRig{repo: filepath.Join(t.TempDir(), "billing"), gate: filepath.Join(t.TempDir(), "go")}
	for _, args := range [][]string{{"init", "-q", r.repo}, {"-C", r.repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "start"}} {
		if out, err := exec.Command(git, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1 $2\" = 'worktree add' ]; then while [ ! -e '" + r.gate + "' ]; do sleep 0.05; done; fi\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "new-workspace-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	open, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Open"})
	if err != nil {
		t.Fatal(err)
	}

	size := core.Size{Width: 1100, Height: 860}
	if idiom == core.IdiomPhone {
		size = core.Size{Width: 390, Height: 844}
	}
	r.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		if idiom == core.IdiomPhone {
			cx.SetTheme(theme.PhoneTheme(""))
		}
		r.st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		r.st.CompactLayout.Set(idiom == core.IdiomPhone)
		if idiom == core.IdiomPhone {
			phoneSheets.Provide(cx, PhoneSheets())
		}
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{newWorkspaceDialog(cx, r.st), ui.Toasts{Toaster: r.st.Toasts}}}
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), nsgotest.Environment(core.Environment{Idiom: idiom, Locale: "en"}))
	r.WaitUntil(30*time.Second, func() bool {
		return r.st.ConnStatus.GetUntracked() == "connected" && len(r.st.Workspaces.GetUntracked()) == 1
	})
	r.Post(func() { r.st.SelectWorkspace(open.Workspace.ID) })
	r.Settle()
	return r
}

func (r *slowWorkspaceRig) setOpen(open bool) {
	r.Post(func() { r.st.NewWorkspaceOpen.Set(open) })
	if open {
		r.WaitFor("id:new-ws-submit", 5*time.Second)
	} else {
		r.WaitForGone("id:new-ws-submit", 5*time.Second)
	}
}

// submitWorktree asks for a worktree named Invoices and closes the dialog while git is at work.
func (r *slowWorkspaceRig) submitWorktree() {
	r.setOpen(true)
	r.Type("id:new-ws-path", r.repo)
	r.Type("id:new-ws-title", "Invoices")
	r.Press("id:new-ws-worktree-switch")
	if r.launch != "" {
		r.Post(func() { r.st.Shell.NewWorkspaceLaunch.Set(r.launch) })
		r.Settle()
	}
	r.Press("id:new-ws-submit")
	r.WaitUntil(5*time.Second, func() bool { return r.st.WorkspaceCreation.GetUntracked() != nil })
	r.setOpen(false)
}

// finish lets git go on and waits until the workspace is there.
func (r *slowWorkspaceRig) finish(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(r.gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.WaitUntil(30*time.Second, func() bool { return r.st.WorkspaceCreation.GetUntracked() == nil })
	r.Settle()
}

func (r *slowWorkspaceRig) selected() string {
	if w := r.st.SelectedWorkspace(); w != nil {
		return w.Title
	}
	return ""
}

// TestCreationLeavesTheNextWorkspaceAlone fills the dialog in for the next task while the worktree of the last one is still being made.
func TestCreationLeavesTheNextWorkspaceAlone(t *testing.T) {
	for name, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(name, func(t *testing.T) {
			r, next := startSlowWorkspace(t, idiom), t.TempDir()
			launch, want := state.LaunchTerminalPrefix, state.PaneTerminal
			if idiom == core.IdiomPhone {
				launch, want = string(state.PaneDiff), state.PaneDiff
			}
			r.launch = launch
			r.submitWorktree()
			r.setOpen(true)
			r.Clear("id:new-ws-path")
			r.Type("id:new-ws-path", next)
			r.Type("id:new-ws-prompt", "Index the notes")
			r.finish(t)
			if !r.Exists("id:new-ws-submit") {
				t.Fatal("the dialog was closed")
			}
			if path, prompt := r.Find("id:new-ws-path").Text, r.Find("id:new-ws-prompt").Text; path != next || prompt != "Index the notes" {
				t.Fatalf("the form holds %q and %q", path, prompt)
			}
			if got := r.selected(); got != "Open" {
				t.Fatalf("the user was taken to %q", got)
			}

			r.WaitFor("text:Created Invoices", 3*time.Second)
			r.Press(`text:"Open"`)
			r.WaitUntil(5*time.Second, func() bool { return r.selected() == "Invoices" })
			if pane := r.st.ActivePane.GetUntracked(); pane != want {
				t.Fatalf("the new workspace opens on %q instead of %q", pane, want)
			}
			r.WaitForGone("id:new-ws-submit", 3*time.Second)
			r.setOpen(true)
			if got := r.Find("id:new-ws-prompt").Text; got != "Index the notes" {
				t.Fatalf("after a look at the new workspace the prompt is %q", got)
			}
		})
	}
}

// TestCreatedWorkspaceIsNotOfferedAgain closes the dialog on its way, and opens it again or not, without a word of the next task.
func TestCreatedWorkspaceIsNotOfferedAgain(t *testing.T) {
	for name, reopen := range map[string]bool{"closed": false, "reopened": true} {
		t.Run(name, func(t *testing.T) {
			r, want := startSlowWorkspace(t, core.IdiomDesktop), "Invoices"
			r.submitWorktree()
			if reopen {
				r.setOpen(true)
				want = "Open"
			}
			r.finish(t)
			if got := r.selected(); got != want {
				t.Fatalf("the user is in %q, want %q", got, want)
			}
			if !reopen {
				r.setOpen(true)
			}
			if path, title := r.Find("id:new-ws-path").Text, r.Find("id:new-ws-title").Text; path != "" || title != "" {
				t.Fatalf("the form still holds %q and %q", path, title)
			}
		})
	}
}
