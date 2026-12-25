//go:build !js

package settings

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// assertNoSecretOnScreen fails when any shown text carries one of the values.
func assertNoSecretOnScreen(t *testing.T, app *nsgotest.App, values ...string) {
	t.Helper()
	for _, s := range app.Texts() {
		for _, v := range values {
			if strings.Contains(s, v) {
				t.Fatalf("a secret value is on screen: %q", s)
			}
		}
	}
}

func SecretsRedactionVisual(t *testing.T) {
	const daemonValue, workspaceValue = "sk-demo-51f0c3a9e7", "kaji-demo-7f3a9c2e1b"
	app, d := fixture.StartTestApp(t, 1280, 900)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "payments-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Payments API"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace

	// 1. A daemon secret from Settings → Secrets: the value field is masked and the saved row shows the name only.
	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "secrets")
	app.WaitFor("id:settings-secrets-empty", 5*time.Second)
	app.Press("id:settings-secrets-add")
	app.Type("id:settings-secrets-name", "STRIPE_KEY")
	app.Type("id:settings-secrets-value", daemonValue)
	app.Settle()
	assertNoSecretOnScreen(t, app, daemonValue)
	app.Screenshot("secrets-01-settings-add")
	app.Press("id:settings-secrets-save")
	app.WaitFor("id:settings-secrets-row-STRIPE_KEY", 5*time.Second)
	app.WaitForGone("id:settings-secrets-form", 3*time.Second)
	app.Settle()
	assertNoSecretOnScreen(t, app, daemonValue)
	app.Screenshot("secrets-02-settings-list")

	// 2. The workspace's environment editor lists the inherited secret locked and adds its own.
	fixture.LeaveSettings(app)
	app.WaitFor("id:ws-row-"+ws.ID, 5*time.Second)
	app.Press("id:ws-row-" + ws.ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)
	app.WaitFor("id:ws-secrets-row-STRIPE_KEY", 5*time.Second)
	if app.Exists("id:ws-secrets-replace-STRIPE_KEY") {
		t.Fatal("an inherited daemon secret is replaceable from the workspace")
	}
	app.ScrollIntoView("id:ws-secrets-add")
	app.Press("id:ws-secrets-add")
	app.Type("id:ws-secrets-name", "DEMO_TOKEN")
	app.Type("id:ws-secrets-value", workspaceValue)
	app.Press("id:ws-secrets-save")
	app.WaitFor("id:ws-secrets-row-DEMO_TOKEN", 5*time.Second)
	app.WaitFor("id:ws-secrets-replace-DEMO_TOKEN", 3*time.Second)
	app.ScrollIntoView("id:ws-secrets-row-DEMO_TOKEN")
	app.Settle()
	assertNoSecretOnScreen(t, app, daemonValue, workspaceValue)
	app.Screenshot("secrets-03-workspace-env")

	// 3. A session prints the injected value; its timeline shows a lock chip in its place.
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Title: "Check token"}, Prompt: "echo $DEMO_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, ag.ID, 20000); err != nil {
		t.Fatal(err)
	}
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:session-tab-"+ag.ID, 5*time.Second)
	app.Press("id:session-tab-" + ag.ID)
	app.WaitFor("id:redacted-chip-DEMO_TOKEN", 10*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Settle()
	assertNoSecretOnScreen(t, app, daemonValue, workspaceValue)
	app.Screenshot("secrets-04-timeline-chip")

	// 4. Reopening the editor shows the names only; Replace starts from an empty value.
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:ws-secrets-row-DEMO_TOKEN", 5*time.Second)
	app.ScrollIntoView("id:ws-secrets-replace-DEMO_TOKEN")
	app.Press("id:ws-secrets-replace-DEMO_TOKEN")
	app.WaitFor("id:ws-secrets-value", 3*time.Second)
	app.Settle()
	assertNoSecretOnScreen(t, app, daemonValue, workspaceValue)
	app.Screenshot("secrets-05-replace")

	list, err := cl.ListSecrets(ctx, protocol.SecretScopeWorkspace, ws.ID)
	if err != nil || len(list) != 1 || list[0].Name != "DEMO_TOKEN" {
		t.Fatalf("workspace secrets = %+v, %v", list, err)
	}
}
