//go:build !js

package modals

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCommitSheetCommitsWhatIsChecked leaves one of two changed files out by its row, on the narrowest phone in large text, and commits the other with a message of its own.
func TestCommitSheetCommitsWhatIsChecked(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(repo, "session"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("session/refresh.go", "package session\n")
	git("init", "-b", "main")
	git("config", "user.name", "Kaji")
	git("config", "user.email", "kaji@example.com")
	git("add", "-A")
	git("commit", "-m", "initial")
	write("session/refresh.go", "package session\n\nvar one = 1\n")
	write("notes.md", "later\n")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "commit-sheet-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "refresh"})
	if err != nil {
		t.Fatal(err)
	}

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneSheets.Provide(cx, PhoneSheets())
		cx.SetTheme(theme.PhoneTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		st.CompactLayout.Set(true)
		return commitDialog(cx, st)
	}, nsgotest.Size(320, 640), nsgotest.Idiom(core.IdiomPhone), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en", FontScale: 1.3}))
	app.WaitUntil(10*time.Second, func() bool {
		return st.ConnStatus.GetUntracked() == "connected" && len(st.Workspaces.GetUntracked()) == 1
	})
	app.Post(func() { st.SelectedWorkspaceID.Set(ws.Workspace.ID) })
	app.Settle()
	app.Post(func() { st.Ship.CommitOpen.Set(true) })

	const code, notes = "id:ship-commit-file-session/refresh.go", "id:ship-commit-file-notes.md"
	app.WaitFor(code, 10*time.Second)
	app.WaitFor("id:ship-commit-submit >> text:Commit · 2 files", 3*time.Second)
	for _, text := range []string{"refresh.go", "session", "+2"} {
		app.WaitFor(code+" >> text:"+text, 3*time.Second)
	}
	for _, id := range []string{code, notes, "id:ship-commit-msg", "id:ship-commit-generate", "id:ship-commit-submit"} {
		f := app.Find(id).WindowFrame()
		if f.Size.Width < 43.5 || f.Size.Height < 43.5 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320.5 {
			t.Errorf("%s is at %+v", id, f)
		}
	}
	if w := app.Find(code).WindowFrame().Size.Width; w < 319 {
		t.Errorf("a file's row is %v wide, want the whole sheet", w)
	}
	if name, counts := app.Find(code+" >> text:refresh.go").WindowFrame(), app.Find(code+" >> text:+2").WindowFrame(); counts.Origin.X < name.Origin.X+name.Size.Width {
		t.Errorf("the counts at %+v are not after the name at %+v", counts, name)
	}

	app.Press(notes)
	app.WaitFor("id:ship-commit-submit >> text:Commit · 1 file", 3*time.Second)
	app.Type("id:ship-commit-msg", "feat: count refreshes")
	app.Press("id:ship-commit-submit")
	app.WaitForGone("id:ship-commit-submit", 5*time.Second)
	app.WaitUntil(15*time.Second, func() bool { return git("log", "-1", "--format=%s") == "feat: count refreshes" })
	if files := git("show", "--name-only", "--format=", "HEAD"); files != "session/refresh.go" {
		t.Fatalf("committed files = %q", files)
	}
	if left := git("status", "--porcelain"); left != "?? notes.md" {
		t.Fatalf("status after the commit = %q", left)
	}

	// Without changes the sheet says so and offers nothing.
	if err := os.Remove(filepath.Join(repo, "notes.md")); err != nil {
		t.Fatal(err)
	}
	app.Post(func() { st.Ship.CommitOpen.Set(true) })
	app.WaitFor("text:No changes", 10*time.Second)
	if app.Exists("id:ship-commit-submit") {
		t.Error("the sheet offers to commit nothing")
	}
}
