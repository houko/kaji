//go:build !js

package hosts

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func DaemonSecurityVisual(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "hosts")
	app.WaitFor("id:settings-tailnet-host", 3*time.Second)
	app.WaitFor("id:settings-nav-access", 3*time.Second)
	app.Screenshot("daemon-security/after-settings-hosts")

	// Access: live sessions, paired devices, and a scoped single-use invitation.
	fixture.SelectSettingsSection(app, "access")
	app.WaitFor("id:access-clients", 3*time.Second)
	app.WaitFor("id:access-client-current", 3*time.Second)
	app.Press("id:access-preset-viewer")
	app.Press("id:access-create-invite")
	app.WaitFor("id:access-invite-link", 3*time.Second)
	app.WaitFor("id:access-pending", 3*time.Second)
	app.Screenshot("daemon-security/after-settings-access")
}

func DaemonLifecycleVisualAcceptance(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 1240)
	app.WaitFor("id:home-surface", 3*time.Second)

	// Settings > General: update checks and mode; Settings > Daemon: command-line tool and the daemon status/restart/logs/diagnostics rows.
	fixture.OpenSettingsSection(app, "general")
	app.WaitFor("id:settings-check-updates", 3*time.Second)
	app.WaitFor("id:settings-update-mode", 3*time.Second)
	fixture.SelectSettingsSection(app, "daemon")
	app.WaitFor("id:settings-cli-row", 3*time.Second)
	app.WaitFor("id:settings-daemon-status", 3*time.Second)
	app.WaitFor("text:PID", 5*time.Second)
	app.WaitFor("id:settings-daemon-restart", 3*time.Second)
	app.WaitFor("id:settings-daemon-manage", 3*time.Second)
	app.Settle()
	app.Screenshot("daemon-lifecycle-settings-general")

	// The logs viewer tails the connected daemon's daemon.log.
	app.Press("id:settings-daemon-logs")
	app.WaitFor("id:daemon-logs-dialog", 3*time.Second)
	app.WaitFor("id:daemon-logs-text", 5*time.Second)
	app.WaitFor("text:daemon listening", 5*time.Second)
	app.Settle()
	app.Screenshot("daemon-lifecycle-logs")
	app.Press("id:daemon-logs-close")
	app.WaitForGone("id:daemon-logs-dialog", 3*time.Second)

	// Storage lists what the daemon keeps on the disk; a new database has nothing to give back.
	app.Press("id:settings-daemon-storage")
	app.WaitFor("id:daemon-storage-dialog", 3*time.Second)
	app.WaitFor("id:storage-database", 10*time.Second)
	app.WaitFor("id:storage-total", 3*time.Second)
	if app.Exists("id:storage-tidy") {
		t.Fatal("a new database offers to be tidied")
	}
	app.Settle()
	app.Screenshot("daemon-lifecycle-storage")
	app.Press("id:daemon-storage-close")
	app.WaitForGone("id:daemon-storage-dialog", 3*time.Second)

	// Diagnostics opens from Settings and can copy the daemon's own report.
	app.Press("id:settings-open-diagnostics")
	app.WaitFor("id:diagnostics-dialog", 3*time.Second)
	app.WaitFor("id:btn-copy-daemon-diagnostics", 3*time.Second)
	app.Settle()
	app.Screenshot("daemon-lifecycle-diagnostics")
}

// startRemoteHost runs a second daemon with one demo workspace, standing in for another machine.
func startRemoteHost(t *testing.T, title string) *server.Daemon {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	dir := filepath.Join(t.TempDir(), title)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: title})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: dir, Title: title}); err != nil {
		t.Fatal(err)
	}
	return d
}

func ConnectedHostsVisualAcceptance(t *testing.T) {
	t.Setenv("KAJI_DEVICE_NAME", "Studio Desktop")
	app, local := fixture.StartTestApp(t, 1280, 820)
	remote := startRemoteHost(t, "billing-api")
	app.WaitFor("id:home-surface", 3*time.Second)

	// The add-host dialog offers pairing links and SSH.
	fixture.OpenFromMore(app, "nav-more-add-host")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Press("id:add-host-method-ssh")
	app.WaitFor("id:add-host-ssh-target", 3*time.Second)
	app.Type("id:add-host-ssh-target", "dev@build-box")
	app.Press("id:add-host-ssh-advanced")
	app.WaitFor("id:add-host-ssh-daemon-password", 3*time.Second)
	app.Type("id:add-host-ssh-daemon-password", "example-secret")
	app.Settle()
	app.Screenshot("connected-hosts/add-host-ssh")
	app.Press("id:add-host-ssh-daemon-password-toggle")
	app.Settle()
	if got := app.Find("id:add-host-ssh-daemon-password").Text; got != "example-secret" {
		t.Fatalf("revealed daemon password = %q, want the typed value kept across the toggle", got)
	}
	app.Screenshot("connected-hosts/add-host-ssh-password-shown")
	app.Press("id:add-host-ssh-daemon-password-toggle")
	app.Settle()
	app.Press("id:add-host-method-pairing")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Screenshot("connected-hosts/add-host")
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)

	// A phone paired with the local daemon shows up as a connected device.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	phone := client.New(client.Options{URL: local.WSURL(), ClientType: protocol.ClientMobile, ClientName: "Pixel 9", Platform: "android"}, client.EventHandlers{})
	if err := phone.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer phone.Close()

	// Adding the second daemon switches to it; the local workspaces stay listed under other hosts; the host switcher's menu adds a host too.
	app.Press("id:btn-host-status")
	app.Press("id:host-menu-add-host")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-name", "Build Server")
	app.Type("id:add-host-url", remote.WSURL())
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)
	app.WaitFor("id:left-sidebar >> text:billing-api", 10*time.Second)
	app.WaitFor("id:sidebar-other-hosts", 10*time.Second)

	// Opening a local workspace from the other-hosts list switches back to the local daemon, and the remote one keeps its host badge.
	localCli := client.New(client.Options{URL: local.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := localCli.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer localCli.Close()
	localWS, err := localCli.ListWorkspaces(ctx, false)
	if err != nil || len(localWS) == 0 {
		t.Fatalf("local workspaces: %v", err)
	}
	app.WaitFor("id:host-ws-status-local-"+localWS[0].ID, 3*time.Second)
	app.Settle()
	app.Screenshot("connected-hosts/other-hosts")
	app.Press("id:host-ws-row-local-" + localWS[0].ID)
	app.WaitFor("id:ws-row-"+localWS[0].ID, 10*time.Second)
	app.WaitFor("id:workspace-surface", 10*time.Second)
	app.WaitFor("text:Build Server", 10*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "devices")
	app.WaitFor("text:Pixel 9", 10*time.Second)
	app.WaitFor("text:Studio Desktop", 5*time.Second)
	app.Settle()
	app.Screenshot("connected-hosts/settings-hosts")

	// Disconnecting the phone removes it from the list.
	phoneSessions, err := phone.ListConnectedClients(ctx, false, false)
	if err != nil || len(phoneSessions.Sessions) == 0 || !phoneSessions.Sessions[0].IsCurrentSession {
		t.Fatalf("phone session: %v", err)
	}
	app.Press("id:device-disconnect-" + phoneSessions.Sessions[0].SessionID)
	app.WaitForGone("text:Pixel 9", 5*time.Second)
}
