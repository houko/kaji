//go:build !js

package fixture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AcceptI18nApp starts a daemon with a git project, a demo bot and a finished demo workspace whose checkout has uncommitted changes, then the app at w×h in idiom with its language set to lang.
func AcceptI18nApp(t *testing.T, lang string, w, h core.Points, idiom core.Idiom) (*nsgotest.App, *client.Client, protocol.CreateWorkspaceResponse) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	repo := filepath.Join(t.TempDir(), "i18n-repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# i18n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	RunGitT(t, repo, "add", "-A")
	RunGitT(t, repo, "commit", "-m", "initial")
	cl := DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Bug Triage", Handle: "triage", Purpose: "Reproduces incoming bugs", Provider: "demo"}); err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "release-notes", InitialAgent: &protocol.AgentConfig{Provider: "demo"}, InitialPrompt: "Draft the release notes"})
	if err != nil || ws.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, ws.Agent.ID, 15000); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# i18n\n\nLocalised everywhere.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(w, h), nsgotest.Idiom(idiom), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"` + lang + `"}`}))
	if idiom == core.IdiomDesktop {
		OpenJournal(app)
	} else {
		app.WaitFor("id:radio-tools", 5*time.Second)
		app.Press("id:radio-tools")
	}
	return app, cl, ws
}
