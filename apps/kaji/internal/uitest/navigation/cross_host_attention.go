//go:build !js

package navigation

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
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// crossHostSeed is a laptop daemon the app connects to, linked to a build server daemon: the laptop's Storage workspace asks a question, and the build server's Deploy staging workspace waits for a permission.
type crossHostSeed struct {
	local, remote *server.Daemon
	host          protocol.ConnectedHost
	remoteCli     *client.Client
	storage       protocol.CreateWorkspaceResponse
	deploy        protocol.CreateWorkspaceResponse
	remoteDir     string
}

// crossHostDemo is the session every seeded workspace runs.
var crossHostDemo = &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}

// crossHostProject makes a git checkout named name under a short neutral path, which keeps the machine's temp directory out of screenshots.
func crossHostProject(t *testing.T, root, name string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, dir, "add", "-A")
	fixture.RunGitT(t, dir, "commit", "-m", "initial")
	return dir
}

// waitPermission waits until session sessionID on cl's daemon waits for a permission.
func waitPermission(t *testing.T, app *nsgotest.App, cl *client.Client, sessionID string) {
	t.Helper()
	app.WaitUntil(10*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, sessionID).PendingPermissions) == 1 })
}

func seedCrossHost(t *testing.T) crossHostSeed {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	start := func() *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	var s crossHostSeed
	s.local, s.remote = start(), start()
	root, err := os.MkdirTemp("/tmp", "hosts-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })

	cl := fixture.DialTestDaemon(t, s.local)
	laptop := crossHostProject(t, filepath.Join(root, "laptop"), "kaji")
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: laptop, Name: "kaji"}); err != nil {
		t.Fatal(err)
	}
	s.host, err = cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: s.remote.WSURL()})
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
	s.storage, err = cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: laptop, Title: "Storage", InitialSession: crossHostDemo, InitialPrompt: "Ask a question about storage"})
	if err != nil || s.storage.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}

	s.remoteCli = fixture.DialTestDaemon(t, s.remote)
	s.remoteDir = crossHostProject(t, filepath.Join(root, "build"), "api")
	if _, err := s.remoteCli.CreateProject(ctx, protocol.CreateProjectRequest{Path: s.remoteDir, Name: "api"}); err != nil {
		t.Fatal(err)
	}
	s.deploy, err = s.remoteCli.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: s.remoteDir, Title: "Deploy staging", InitialSession: crossHostDemo, InitialPrompt: "Run shell verification with permission"})
	if err != nil || s.deploy.Session == nil {
		t.Fatalf("create remote workspace: %v", err)
	}
	return s
}

// startCrossHostApp starts the app on the laptop daemon at the size Home shows its detail pane.
func startCrossHostApp(t *testing.T, s crossHostSeed) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: s.local.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1440, 900), nsgotest.Idiom(core.IdiomDesktop), fixture.FocusingViews(), fixture.EnglishStorage(nil))
}

// CrossHostAttention covers Home across hosts: a permission waiting on a host the laptop daemon links to shows on the laptop's Home among its own rows, each with its host's badge; the host filter keeps one host's rows; Approve on the row resolves the permission on that host; the command center's Needs you lists the other host's waits too; and once that host goes away its rows grey out as offline with their actions off.
func CrossHostAttention(t *testing.T) {
	s := seedCrossHost(t)
	app := startCrossHostApp(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	waitPermission(t, app, s.remoteCli, s.deploy.Session.ID)
	remoteKey := state.RemoteHostKey(s.host.ID, s.deploy.Workspace.ID)
	storageKey := s.storage.Workspace.ID

	// 1. The build server's permission shows under Needs you with its host's badge, beside the laptop's question with the laptop's.
	app.WaitFor("id:home-section-needs >> id:home-row-"+remoteKey, 15*time.Second)
	app.WaitFor("id:host-badge-"+remoteKey+" >> text:Build Server", 3*time.Second)
	app.WaitFor("id:home-section-needs >> id:home-row-"+storageKey, 10*time.Second)
	app.WaitFor("id:host-badge-"+storageKey, 3*time.Second)
	app.WaitFor("id:home-approve-"+remoteKey, 3*time.Second)
	if app.Exists("id:home-done-" + remoteKey) {
		t.Fatal("a remote row offers Done, which acts on the active host")
	}
	app.WaitFor("id:home-hosts-face >> text:All hosts", 3*time.Second)
	fixture.ExpireToasts(app)
	app.HoverOut()
	app.Settle()
	app.Screenshot("home/after-cross-host")

	// 2. The host filter keeps the build server's rows alone, then all hosts again.
	app.Press("id:home-hosts")
	app.Press("id:home-hosts-" + s.host.ID)
	app.WaitForGone("id:home-row-"+storageKey, 5*time.Second)
	app.WaitFor("id:home-row-"+remoteKey, 3*time.Second)
	app.WaitFor("id:home-hosts-face >> text:Build Server", 3*time.Second)
	if got := app.Find("id:nav-home-count").Text; got != "2" {
		t.Fatalf("Home counts %s waiting workspaces with its list on one host, want both hosts' 2", got)
	}
	app.Press("id:home-hosts")
	app.Press("id:home-hosts-all")
	app.WaitFor("id:home-row-"+storageKey, 5*time.Second)

	// The host switcher marks the hosts that wait on the user.
	app.Press("id:btn-host-status")
	app.WaitFor("id:host-menu-pair", 3*time.Second)
	app.WaitFor("id:host-waits-"+s.host.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("hosts/menu")
	app.Key("escape")
	app.WaitForGone("id:host-menu-pair", 3*time.Second)

	// Settings names the host whose daemon it sets up, and offers the others.
	app.Press("id:nav-settings")
	app.WaitFor("id:settings-page-general", 5*time.Second)
	name := app.Find("id:settings-host >> text:/./").Text
	app.WaitFor("id:settings-page-general >> text:"+name, 3*time.Second)
	app.Settle()
	app.Screenshot("hosts/settings")
	app.Press("id:settings-host")
	app.WaitFor("id:host-waits-"+s.host.ID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:host-waits-"+s.host.ID, 3*time.Second)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:home-approve-"+remoteKey, 5*time.Second)

	// 3. Approve on the row resolves the permission on the build server, through the laptop daemon's link.
	app.Press("id:home-approve-" + remoteKey)
	app.WaitUntil(10*time.Second, func() bool {
		return len(fixture.SessionAttention(t, s.remoteCli, s.deploy.Session.ID).PendingPermissions) == 0
	})
	if app.Exists("id:workspace-surface") || !app.Exists("id:home-surface") {
		t.Fatal("approving a remote row left Home")
	}

	// 4. The command center's Needs you lists another permission on the build server before the laptop's question.
	migrate, err := s.remoteCli.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: s.remoteDir, Title: "Migrate db", InitialSession: crossHostDemo, InitialPrompt: "Run shell verification with permission"})
	if err != nil || migrate.Session == nil {
		t.Fatalf("create remote workspace: %v", err)
	}
	waitPermission(t, app, s.remoteCli, migrate.Session.ID)
	migrateKey := state.RemoteHostKey(s.host.ID, migrate.Workspace.ID)
	app.HoverOut()
	app.Focus("id:home-dispatch-input")
	// The laptop lists the build server's sessions again 12 seconds of the app's clock after its last list (the one after Approve), checked on a 3 second tick, so the next list can start up to 15 seconds later; a target moves that clock only as the test advances it.
	app.Advance(16 * time.Second)
	app.WaitFor("id:home-section-needs >> id:home-row-"+migrateKey, 10*time.Second)
	fixture.OpenPalette(app, "")
	app.WaitFor("id:cc-needs-1 >> text:Migrate db", 5*time.Second)
	app.WaitFor("id:cc-needs-1 >> text:/Build Server/", 3*time.Second)
	app.WaitFor("id:cc-needs-2 >> text:Storage", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 3*time.Second)

	// 5. With the build server gone its rows grey out as offline, their answers and Open off; the laptop's rows still answer.
	s.remote.Close()
	app.WaitFor("id:home-offline-"+migrateKey, 20*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:home-approve-" + migrateKey).Props.Disabled })
	if !app.Find("id:home-deny-"+migrateKey).Props.Disabled || !app.Find("id:home-open-"+migrateKey).Props.Disabled {
		t.Fatal("an offline host's row still offers its actions")
	}
	if app.Exists("id:home-offline-" + storageKey) {
		t.Fatal("the laptop's row turned offline with the build server")
	}
	app.WaitFor("id:home-option-"+storageKey+"-1", 3*time.Second)
	app.Press("id:home-select-" + migrateKey)
	app.Focus("id:home-list")
	app.Key("a")
	app.Settle()
	if !app.Exists("id:home-offline-" + migrateKey) {
		t.Fatal("a on an offline row did something")
	}
	fixture.ExpireToasts(app)
	app.HoverOut()
	app.Settle()
	app.Screenshot("home/after-host-offline")
	app.Press("id:home-offline-" + migrateKey)
	app.WaitFor("id:settings-item-tunnels.target-"+s.host.ID, 5*time.Second)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:home-offline-"+migrateKey, 5*time.Second)
	app.WaitFor("id:home-option-"+storageKey+"-1", 3*time.Second)
}

// DesktopPetOpensRemoteSession: a session of another host the desktop pet stands for opens itself once the app has switched to that host, not the one that waits longer in its workspace.
func DesktopPetOpensRemoteSession(t *testing.T) {
	s := seedCrossHost(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	second, err := s.remoteCli.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: s.deploy.Workspace.ID, Config: *crossHostDemo})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: s.local.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1440, 900), nsgotest.Idiom(core.IdiomDesktop), fixture.FocusingViews(), fixture.EnglishStorage(nil))
	waitPermission(t, app, s.remoteCli, s.deploy.Session.ID)
	app.WaitFor("id:home-section-needs >> id:home-row-"+state.RemoteHostKey(s.host.ID, s.deploy.Workspace.ID), 15*time.Second)
	opened := 0
	app.Post(func() {
		st.OpenPetSession(state.PetSession{HostID: s.host.ID, WorkspaceID: s.deploy.Workspace.ID, SessionID: second.ID, Kind: state.AttentionWorking}, func() { opened++ })
	})
	fixture.WaitState(t, app, 15*time.Second, func() bool { return opened > 0 })
	if got := fixture.ReadState(app, st.SelectedSessionID.Get); got != second.ID || opened != 1 {
		t.Fatalf("opened session %q %d times, want %q once and not %q, which asks", got, opened, second.ID, s.deploy.Session.ID)
	}
}
