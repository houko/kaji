//go:build !js

package hosts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionMoveSeed is a laptop daemon linked to a build server daemon: a git workspace whose idle session has unpushed and uncommitted work, and a second session that asked to continue on the build server.
type sessionMoveSeed struct {
	ws        protocol.CreateWorkspaceResponse
	asking    protocol.CreateWorkspaceResponse
	host      protocol.ConnectedHost
	remoteCli *client.Client
}

func seedSessionMove(t *testing.T, local, remote *server.Daemon) sessionMoveSeed {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "move-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	origin := filepath.Join(root, "billing-api.git")
	laptop := filepath.Join(root, "laptop", "billing-api")
	buildBox := filepath.Join(root, "build", "billing-api")
	fixture.MoveGit(t, root, "init", "--quiet", "--bare", "-b", "main", origin)
	fixture.MoveGit(t, root, "clone", "--quiet", origin, laptop)
	fixture.MoveGit(t, laptop, "config", "user.email", "dev@example.com")
	fixture.MoveGit(t, laptop, "config", "user.name", "Demo Dev")
	for name, body := range map[string]string{"invoice.go": "package billing\n", ".gitignore": ".env\n"} {
		if err := os.WriteFile(filepath.Join(laptop, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture.MoveGit(t, laptop, "add", ".")
	fixture.MoveGit(t, laptop, "commit", "--quiet", "-m", "initial")
	fixture.MoveGit(t, laptop, "push", "--quiet", "origin", "main")
	fixture.MoveGit(t, laptop, "switch", "--quiet", "-c", "feature/retry-invoices")
	if err := os.WriteFile(filepath.Join(laptop, "retry.go"), []byte("package billing\n\nfunc Retry() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.MoveGit(t, laptop, "add", ".")
	fixture.MoveGit(t, laptop, "commit", "--quiet", "-m", "retry failed invoices")
	fixture.MoveGit(t, root, "clone", "--quiet", origin, buildBox)

	var s sessionMoveSeed
	s.remoteCli = client.New(client.Options{URL: remote.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := s.remoteCli.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.remoteCli.Close() })
	if _, err := s.remoteCli.CreateProject(ctx, protocol.CreateProjectRequest{Path: buildBox, Name: "billing-api"}); err != nil {
		t.Fatal(err)
	}

	cl := client.New(client.Options{URL: local.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s.host, err = cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: remote.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		hosts, err := cl.ListHubHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(hosts) == 1 && hosts[0].Status == "online" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host link never came online: %+v", hosts)
		}
		time.Sleep(50 * time.Millisecond)
	}

	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: laptop, Name: "billing-api"})
	if err != nil {
		t.Fatal(err)
	}
	s.ws, err = cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		ProjectID:      proj.ID,
		Cwd:            laptop,
		Title:          "Retry failed invoices",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Retry failed invoices"},
		InitialPrompt:  "Retry failed invoices with backoff",
	})
	if err != nil || s.ws.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, s.ws.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"invoice.go": "package billing\n\nconst MaxRetries = 3\n", "NOTES.md": "retry with backoff\n", ".env": "STRIPE_KEY=example\n"} {
		if err := os.WriteFile(filepath.Join(laptop, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// The second session works in a plain folder and asks to continue on the build server.
	notes := filepath.Join(root, "release-notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	s.asking, err = cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            notes,
		Title:          "Release notes",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release notes"},
		InitialPrompt:  "Draft the release notes, then continue on Build Server",
	})
	if err != nil || s.asking.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, s.asking.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	return s
}

func SessionHostMigrationVisualAcceptance(t *testing.T) {
	local, remote := fixture.StartMoveDaemons(t)
	seed := seedSessionMove(t, local, remote)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: local.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	fixture.OpenJournal(app)
	sessionID := seed.ws.Session.ID

	// The session menu opens the sheet with the connected host picked and the estimate of what moves.
	app.WaitFor("id:ws-row-"+seed.ws.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + seed.ws.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)
	fixture.ShowTools(app)
	app.RightClick("id:session-tab-" + sessionID)
	app.Press("id:session-tab-move-" + sessionID)
	app.WaitFor("id:session-move-dialog", 3*time.Second)
	app.WaitFor("id:session-move-summary", 15*time.Second)
	if got := app.Find("id:session-move-summary").Text; !strings.Contains(got, "2 files") || !strings.Contains(got, "1 unpushed commit") {
		t.Fatalf("estimate summary %q", got)
	}
	app.WaitFor("text:Into billing-api", 3*time.Second)
	app.WaitFor("text:Move to Build Server", 3*time.Second)
	app.Settle()
	app.Screenshot("session-host-migration/estimate")

	// The transfer ends with a receipt naming the branch the build server continues on.
	app.Press("id:session-move-start")
	app.WaitFor("id:session-move-receipt", 30*time.Second)
	app.WaitFor("text:Continued on Build Server", 3*time.Second)
	app.WaitFor("text:Branch feature/retry-invoices", 3*time.Second)
	app.Settle()
	app.Screenshot("session-host-migration/receipt")

	// The source stays read-only with a link to the new session.
	app.Press("id:session-move-close")
	app.WaitForGone("id:session-move-dialog", 3*time.Second)
	app.WaitFor("id:session-moved-banner", 5*time.Second)
	app.WaitFor("text:Moved to Build Server. This conversation is read-only here.", 3*time.Second)
	app.Settle()
	app.Screenshot("session-host-migration/moved-banner")

	// A session that asked to move shows a confirmation card; Review opens the sheet for that host, which reports why this folder cannot move.
	app.Press("id:ws-row-" + seed.asking.Workspace.ID)
	app.WaitFor("id:session-move-proposal", 10*time.Second)
	app.WaitFor("text:/The session asks to continue on Build Server/", 3*time.Second)
	app.Settle()
	app.Screenshot("session-host-migration/proposal-card")
	app.Press("id:session-move-proposal-review")
	app.WaitFor("id:session-move-dialog", 3*time.Second)
	app.WaitFor("id:session-move-blocker-not_git_repo", 15*time.Second)
	app.Settle()
	app.Screenshot("session-host-migration/blocked")
	app.Key("escape")
	app.WaitForGone("id:session-move-dialog", 3*time.Second)
	app.Press("id:session-move-proposal-dismiss")
	app.WaitForGone("id:session-move-proposal", 5*time.Second)

	// Open on Build Server switches to the build server with the continued session and its conversation.
	app.Press("id:ws-row-" + seed.ws.Workspace.ID)
	app.WaitFor("id:session-moved-open", 5*time.Second)
	app.Press("id:session-moved-open")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var moved protocol.SessionSnapshot
	app.WaitUntil(10*time.Second, func() bool {
		sessions, err := seed.remoteCli.ListSessions(ctx, "", false)
		if err != nil || len(sessions) != 1 {
			return false
		}
		moved = sessions[0]
		return true
	})
	if moved.Labels[protocol.LabelContinuedFrom] == "" || moved.Status != protocol.SessionStatusIdle {
		t.Fatalf("continued session %+v", moved)
	}
	app.WaitFor("id:session-tab-"+moved.ID, 15*time.Second)
	app.WaitFor("id:user-message >> text:Retry failed invoices with backoff", 10*time.Second)
	if app.Exists("id:session-moved-banner") {
		t.Fatal("the continued session shows the moved banner")
	}
	app.Settle()
	app.Screenshot("session-host-migration/destination")
}
