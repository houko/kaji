//go:build !js

package hosts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

func LiveWorkspaceMirrorVisualAcceptance(t *testing.T) {
	local, remote := fixture.StartMoveDaemons(t)
	seed := fixture.SeedWorkspaceMirror(t, local, remote)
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
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: local.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(map[string]string{"kaji.remoteHosts": string(pref)}))

	// The build server's workspace offers a mirror into this machine's checkout of the same repository.
	row := "id:host-ws-row-build-" + seed.RemoteWS.ID
	app.WaitFor(row, 15*time.Second)
	app.RightClick(row)
	app.Press("id:host-ws-mirror-build-" + seed.RemoteWS.ID)
	app.WaitFor("id:workspace-mirror-dialog", 3*time.Second)
	app.WaitFor("text:Retry failed invoices on Build Server", 3*time.Second)
	app.WaitFor("id:workspace-mirror-plan", 15*time.Second)
	app.WaitFor("text:Checks out kaji-mirror/feature/retry-invoices", 3*time.Second)
	app.Settle()
	app.Screenshot("live-workspace-mirror/dialog")

	app.Press("id:workspace-mirror-start")
	app.WaitForGone("id:workspace-mirror-dialog", 15*time.Second)

	// The checkout's workspace says where it is mirrored from once the first apply lands, and offers to pause or stop.
	app.Press("id:ws-row-" + seed.LocalWS.ID)
	app.WaitFor("id:workspace-mirror-bar", 10*time.Second)
	app.WaitFor("text:Mirroring from Build Server · live", 30*time.Second)
	waitForFile(t, filepath.Join(seed.Checkout, "retry.go"), "package billing\n\nfunc Retry() {}\n")
	app.WaitFor("text:kaji-mirror/feature/retry-invoices", 15*time.Second)
	app.WaitFor("id:workspace-mirror-pause", 3*time.Second)
	app.Settle()
	app.Screenshot("live-workspace-mirror/bar-live")

	// Editing the checkout pauses the mirror at the next change instead of overwriting the edit.
	if err := os.WriteFile(filepath.Join(seed.Checkout, "DEBUG.md"), []byte("local notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed.Source, "retry.go"), []byte("package billing\n\nfunc Retry() { backoff() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:Mirror paused · Local changes detected", 30*time.Second)
	app.Settle()
	app.Screenshot("live-workspace-mirror/bar-paused")
	app.WaitFor("id:workspace-mirror-resume", 3*time.Second)
	app.WaitFor("text:Stop and switch back to main", 3*time.Second)
	if app.Exists("id:workspace-mirror-pause") {
		t.Fatal("a paused mirror offers Pause")
	}

	// Stopping leaves the checkout where it is and removes the strip.
	app.Press("id:workspace-mirror-stop")
	app.WaitForGone("id:workspace-mirror-bar", 10*time.Second)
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
