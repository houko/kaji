//go:build !js

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BackupModel shows a turn whose model refuses the account and which a backup model finishes, and edits the list of backup models in Settings.
func BackupModel(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	careful, fast := protocol.BackupModel{Provider: "demo", Model: "kaji-careful"}, protocol.BackupModel{Provider: "demo", Model: "kaji-fast"}
	cfg.BackupModels = []protocol.BackupModel{careful}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "backup-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Backup demo\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Nightly build",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Test fixer"},
		InitialPrompt:  "Fix the failing test without the fast model",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:model-handover-row", 10*time.Second)
	app.WaitFor("text:"+locales.In("en").ModelHandover("Kaji Demo Agent · Kaji Demo Fast", "Kaji Demo Agent · Kaji Demo Careful"), 5*time.Second)
	app.WaitFor("text:API Error: 403 This account has no access to the model", 5*time.Second)
	if app.Exists("id:chat-repair") {
		t.Error("the turn shows an error although another model went on")
	}
	wait, err := cl.WaitForFinish(ctx, res.Session.ID, int(time.Minute.Milliseconds()))
	if err != nil {
		t.Fatal(err)
	}
	if wait.TimedOut || wait.Session.Status != protocol.SessionStatusIdle || wait.Session.Model != "kaji-careful" {
		t.Fatalf("the backup did not finish: timedOut=%v status=%s model=%s", wait.TimedOut, wait.Session.Status, wait.Session.Model)
	}
	app.Settle()
	app.ScrollIntoView("id:model-handover-row")
	app.Settle()
	app.Screenshot("backup-model-row")

	saved := func(want ...protocol.BackupModel) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool {
			cfg, err := cl.GetDaemonConfig(ctx)
			return err == nil && slices.Equal(cfg.BackupModels, want)
		})
	}
	cfg.BackupModels = []protocol.BackupModel{careful, fast}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	fixture.OpenSettingsSection(app, "models")
	app.WaitFor("id:backup-model-demo-kaji-fast", 5*time.Second)
	app.Screenshot("backup-model-settings")
	app.Press("id:backup-model-up-demo-kaji-fast")
	saved(fast, careful)
	app.Press("id:backup-model-remove-demo-kaji-fast")
	saved(careful)
}
