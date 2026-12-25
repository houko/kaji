//go:build !js

package automation

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HeaderRun runs a workspace's service from its header, opens its menu, stops it with the keyboard, and finds it in the command center and marked in the sidebar.
func HeaderRun(t *testing.T) {
	app, cl, session := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	const wait = 8 * time.Second
	other, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Release notes"})
	if err != nil {
		t.Fatal(err)
	}
	// The scripts only sleep: the service counts as up because this answers in its place.
	up := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(up.Close)
	config := fmt.Sprintf("scripts:\n  - id: test\n    name: tests\n    command: sleep 60\n  - id: web\n    name: dev server\n    command: sleep 60\n    healthUrl: %s\n", up.URL)
	if err := os.WriteFile(filepath.Join(session.Cwd, "kaji.yaml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	run, stop, mark := "id:ws-header >> label:Run dev server", "id:ws-header >> label:Stop dev server", "id:ws-running-"+session.WorkspaceID

	app.WaitFor(run, wait)
	if app.Exists(mark) || app.Exists("id:ws-run-open") {
		t.Fatal("a script shows as running before any was started")
	}
	app.Settle()
	app.Screenshot("header-run/01-idle")
	app.Press("id:ws-run")
	app.WaitFor(stop, wait)
	app.WaitFor(mark, wait)
	app.WaitFor("id:ws-run-open", 20*time.Second)
	app.Press("id:ws-run-menu")
	app.WaitFor("id:ws-run-test >> text:Run tests", wait)
	app.WaitFor("id:ws-run-web >> text:Stop dev server", wait)
	app.Settle()
	app.Screenshot("header-run/02-running")
	app.Press("id:ws-run-scripts")
	app.WaitFor("id:pane-scripts", wait)

	// The mark stays while another workspace, which has no scripts, is open.
	app.Press("id:ws-row-" + other.Workspace.ID)
	app.WaitForGone("id:ws-run-controls", wait)
	app.WaitFor(mark, wait)
	app.Settle()
	app.Screenshot("header-run/03-elsewhere")
	app.Press("id:ws-row-" + session.WorkspaceID)
	app.WaitFor(stop, wait)

	app.Key("mod+alt+r")
	app.WaitFor(run, wait)
	app.WaitForGone(mark, wait)
	app.WaitForGone("id:ws-run-open", wait)
	fixture.OpenPalette(app, "Run tests")
	app.WaitFor("id:command-center-palette >> text:sleep 60", wait)
}
