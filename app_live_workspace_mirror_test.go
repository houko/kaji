//go:build !js

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/daemon/server"
	"github.com/yldm/kaji/pkg/protocol"
)

// mirrorSeed is a laptop daemon linked to a build server whose workspace has an unpushed commit and uncommitted work, and the laptop's own clean checkout of the same repository as a workspace.
type mirrorSeed struct {
	remoteWS protocol.Workspace
	localWS  protocol.Workspace
	source   string
	checkout string
}

func seedWorkspaceMirror(t *testing.T, local, remote *server.Daemon) mirrorSeed {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "mirror-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	var s mirrorSeed
	origin := filepath.Join(root, "billing-api.git")
	s.source = filepath.Join(root, "build", "billing-api")
	s.checkout = filepath.Join(root, "laptop", "billing-api")
	moveGit(t, root, "init", "--quiet", "--bare", "-b", "main", origin)
	moveGit(t, root, "clone", "--quiet", origin, s.source)
	moveGit(t, s.source, "config", "user.email", "dev@example.com")
	moveGit(t, s.source, "config", "user.name", "Demo Dev")
	for name, body := range map[string]string{"invoice.go": "package billing\n", ".gitignore": ".env\n"} {
		if err := os.WriteFile(filepath.Join(s.source, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	moveGit(t, s.source, "add", ".")
	moveGit(t, s.source, "commit", "--quiet", "-m", "initial")
	moveGit(t, s.source, "push", "--quiet", "origin", "main")
	moveGit(t, root, "clone", "--quiet", origin, s.checkout)
	moveGit(t, s.source, "switch", "--quiet", "-c", "feature/retry-invoices")
	if err := os.WriteFile(filepath.Join(s.source, "retry.go"), []byte("package billing\n\nfunc Retry() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	moveGit(t, s.source, "add", ".")
	moveGit(t, s.source, "commit", "--quiet", "-m", "retry failed invoices")
	if err := os.WriteFile(filepath.Join(s.source, "invoice.go"), []byte("package billing\n\nconst MaxRetries = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	remoteCli := client.New(client.Options{URL: remote.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := remoteCli.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer remoteCli.Close()
	rproj, err := remoteCli.CreateProject(ctx, protocol.CreateProjectRequest{Path: s.source, Name: "billing-api"})
	if err != nil {
		t.Fatal(err)
	}
	rws, err := remoteCli.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: rproj.ID, Cwd: s.source, Title: "Retry failed invoices"})
	if err != nil {
		t.Fatal(err)
	}
	s.remoteWS = rws.Workspace

	cl := client.New(client.Options{URL: local.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: remote.WSURL()}); err != nil {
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
	lproj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: s.checkout, Name: "billing-api"})
	if err != nil {
		t.Fatal(err)
	}
	lws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: lproj.ID, Cwd: s.checkout, Title: "billing-api checkout"})
	if err != nil {
		t.Fatal(err)
	}
	s.localWS = lws.Workspace
	return s
}

func TestKajiLiveWorkspaceMirrorVisualAcceptance(t *testing.T) {
	local, remote := startMoveDaemons(t)
	seed := seedWorkspaceMirror(t, local, remote)
	// The build server is also a saved host of the app, so its workspaces are listed beside the laptop's.
	saved, err := json.Marshal([]state.HostEntry{{ID: "build", Name: "Build Server", URL: remote.WSURL(), Color: "amber"}})
	if err != nil {
		t.Fatal(err)
	}
	pref, err := json.Marshal(map[string]any{"version": 0, "value": string(saved)})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: local.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), englishStorage(map[string]string{"kaji.remoteHosts": string(pref)}))

	// The build server's workspace offers a mirror into this machine's checkout of the same repository.
	row := "id:host-ws-row-build-" + seed.remoteWS.ID
	app.WaitFor(row, 15*time.Second)
	app.RightClick(row)
	app.Press("id:host-ws-mirror-build-" + seed.remoteWS.ID)
	app.WaitFor("id:workspace-mirror-dialog", 3*time.Second)
	app.WaitFor("text:Retry failed invoices on Build Server", 3*time.Second)
	app.WaitFor("id:workspace-mirror-plan", 15*time.Second)
	app.WaitFor("text:Checks out kaji-mirror/feature/retry-invoices", 3*time.Second)
	app.Settle()
	app.Screenshot("live-workspace-mirror/dialog")

	app.Press("id:workspace-mirror-start")
	app.WaitForGone("id:workspace-mirror-dialog", 15*time.Second)

	// The checkout's workspace says where it is mirrored from once the first apply lands.
	app.Press("id:ws-row-" + seed.localWS.ID)
	app.WaitFor("id:workspace-mirror-chip", 10*time.Second)
	app.WaitFor("text:Mirroring from Build Server · live", 30*time.Second)
	waitForFile(t, filepath.Join(seed.checkout, "retry.go"), "package billing\n\nfunc Retry() {}\n")
	app.Settle()
	app.Screenshot("live-workspace-mirror/chip-live")

	// Editing the checkout pauses the mirror at the next change instead of overwriting the edit.
	if err := os.WriteFile(filepath.Join(seed.checkout, "DEBUG.md"), []byte("local notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed.source, "retry.go"), []byte("package billing\n\nfunc Retry() { backoff() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:Mirror paused · Local changes detected", 30*time.Second)
	app.Settle()
	app.Screenshot("live-workspace-mirror/chip-paused")
	if nsgotest.Target() == "macos" {
		// Under -target macos a press on a workspace header menu (this chip's, and the existing board status menu's alike) does not open it, so the menu is exercised headless only.
		return
	}
	app.Press("id:workspace-mirror-chip")
	app.WaitFor("id:workspace-mirror-resume", 3*time.Second)
	app.WaitFor("text:Stop and switch back to main", 3*time.Second)
	app.Settle()
	app.Screenshot("live-workspace-mirror/chip-menu")

	// Stopping leaves the checkout where it is and removes the chip.
	app.Press("id:workspace-mirror-stop")
	app.WaitForGone("id:workspace-mirror-chip", 10*time.Second)
}

// waitForFile waits until path holds body.
func waitForFile(t *testing.T, path, body string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil && string(b) == body {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never held %q", path, body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
