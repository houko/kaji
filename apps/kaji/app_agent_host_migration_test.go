//go:build !js

package main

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
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
)

// agentMoveSeed is a laptop daemon linked to a build server daemon: a git workspace whose idle agent has unpushed and uncommitted work, and a second agent that asked to continue on the build server.
type agentMoveSeed struct {
	ws        protocol.CreateWorkspaceResponse
	asking    protocol.CreateWorkspaceResponse
	host      protocol.ConnectedHost
	remoteCli *client.Client
}

func moveGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func seedAgentMove(t *testing.T, local, remote *server.Daemon) agentMoveSeed {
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
	moveGit(t, root, "init", "--quiet", "--bare", "-b", "main", origin)
	moveGit(t, root, "clone", "--quiet", origin, laptop)
	moveGit(t, laptop, "config", "user.email", "dev@example.com")
	moveGit(t, laptop, "config", "user.name", "Demo Dev")
	for name, body := range map[string]string{"invoice.go": "package billing\n", ".gitignore": ".env\n"} {
		if err := os.WriteFile(filepath.Join(laptop, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	moveGit(t, laptop, "add", ".")
	moveGit(t, laptop, "commit", "--quiet", "-m", "initial")
	moveGit(t, laptop, "push", "--quiet", "origin", "main")
	moveGit(t, laptop, "switch", "--quiet", "-c", "feature/retry-invoices")
	if err := os.WriteFile(filepath.Join(laptop, "retry.go"), []byte("package billing\n\nfunc Retry() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	moveGit(t, laptop, "add", ".")
	moveGit(t, laptop, "commit", "--quiet", "-m", "retry failed invoices")
	moveGit(t, root, "clone", "--quiet", origin, buildBox)

	var s agentMoveSeed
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
		ProjectID:     proj.ID,
		Cwd:           laptop,
		Title:         "Retry failed invoices",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Retry failed invoices"},
		InitialPrompt: "Retry failed invoices with backoff",
	})
	if err != nil || s.ws.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, s.ws.Agent.ID, 20000); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"invoice.go": "package billing\n\nconst MaxRetries = 3\n", "NOTES.md": "retry with backoff\n", ".env": "STRIPE_KEY=example\n"} {
		if err := os.WriteFile(filepath.Join(laptop, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// The second agent works in a plain folder and asks to continue on the build server.
	notes := filepath.Join(root, "release-notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	s.asking, err = cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           notes,
		Title:         "Release notes",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release notes"},
		InitialPrompt: "Draft the release notes, then continue on Build Server",
	})
	if err != nil || s.asking.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, s.asking.Agent.ID, 20000); err != nil {
		t.Fatal(err)
	}
	return s
}

// startMoveDaemons starts the laptop daemon the app connects to and the build server daemon it links to.
func startMoveDaemons(t *testing.T) (local, remote *server.Daemon) {
	t.Helper()
	start := func() *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	return start(), start()
}

func TestKajiAgentHostMigrationVisualAcceptance(t *testing.T) {
	local, remote := startMoveDaemons(t)
	seed := seedAgentMove(t, local, remote)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: local.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	agentID := seed.ws.Agent.ID

	// The agent menu opens the sheet with the connected host picked and the estimate of what moves.
	app.WaitFor("id:ws-row-"+seed.ws.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + seed.ws.Workspace.ID)
	app.WaitFor("id:agent-conversation", 5*time.Second)
	app.RightClick("id:agent-tab-" + agentID)
	app.Press("id:agent-tab-move-" + agentID)
	app.WaitFor("id:agent-move-dialog", 3*time.Second)
	app.WaitFor("id:agent-move-summary", 15*time.Second)
	if got := app.Find("id:agent-move-summary").Text; !strings.Contains(got, "2 files") || !strings.Contains(got, "1 unpushed commit") {
		t.Fatalf("estimate summary %q", got)
	}
	app.WaitFor("text:Into billing-api", 3*time.Second)
	app.WaitFor("text:Move to Build Server", 3*time.Second)
	app.Settle()
	app.Screenshot("agent-host-migration/estimate")

	// The transfer ends with a receipt naming the branch the build server continues on.
	app.Press("id:agent-move-start")
	app.WaitFor("id:agent-move-receipt", 30*time.Second)
	app.WaitFor("text:Continued on Build Server", 3*time.Second)
	app.WaitFor("text:Branch feature/retry-invoices", 3*time.Second)
	app.Settle()
	app.Screenshot("agent-host-migration/receipt")

	// The source stays read-only with a link to the new agent.
	app.Press("id:agent-move-close")
	app.WaitForGone("id:agent-move-dialog", 3*time.Second)
	app.WaitFor("id:agent-moved-banner", 5*time.Second)
	app.WaitFor("text:Moved to Build Server. This conversation is read-only here.", 3*time.Second)
	app.Settle()
	app.Screenshot("agent-host-migration/moved-banner")

	// An agent that asked to move shows a confirmation card; Review opens the sheet for that host, which reports why this folder cannot move.
	app.Press("id:ws-row-" + seed.asking.Workspace.ID)
	app.WaitFor("id:agent-move-proposal", 10*time.Second)
	app.WaitFor("text:/The agent asks to continue on Build Server/", 3*time.Second)
	app.Settle()
	app.Screenshot("agent-host-migration/proposal-card")
	app.Press("id:agent-move-proposal-review")
	app.WaitFor("id:agent-move-dialog", 3*time.Second)
	app.WaitFor("id:agent-move-blocker-not_git_repo", 15*time.Second)
	app.Settle()
	app.Screenshot("agent-host-migration/blocked")
	app.Key("escape")
	app.WaitForGone("id:agent-move-dialog", 3*time.Second)
	app.Press("id:agent-move-proposal-dismiss")
	app.WaitForGone("id:agent-move-proposal", 5*time.Second)

	// Open on Build Server switches to the build server with the continued agent and its conversation.
	app.Press("id:ws-row-" + seed.ws.Workspace.ID)
	app.WaitFor("id:agent-moved-open", 5*time.Second)
	app.Press("id:agent-moved-open")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var moved protocol.AgentSnapshot
	app.WaitUntil(10*time.Second, func() bool {
		agents, err := seed.remoteCli.ListAgents(ctx, "", false)
		if err != nil || len(agents) != 1 {
			return false
		}
		moved = agents[0]
		return true
	})
	if moved.Labels[protocol.LabelContinuedFrom] == "" || moved.Status != protocol.AgentStatusIdle {
		t.Fatalf("continued agent %+v", moved)
	}
	app.WaitFor("id:agent-tab-"+moved.ID, 15*time.Second)
	app.WaitFor("id:user-message >> text:Retry failed invoices with backoff", 10*time.Second)
	if app.Exists("id:agent-moved-banner") {
		t.Fatal("the continued agent shows the moved banner")
	}
	app.Settle()
	app.Screenshot("agent-host-migration/destination")
}
