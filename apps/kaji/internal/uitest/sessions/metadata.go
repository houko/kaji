//go:build !js

package sessions

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
)

// AIMetadataVisual covers the metadata generation surfaces: the generate button of Ship's Commit… dialog, the pull request drafting button, and the Metadata generation settings section.
func AIMetadataVisual(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Ship's Commit… dialog: a blank message is allowed (the daemon drafts it) and a sparkle button drafts one on demand.
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:ship-menu")
	app.WaitFor("id:ship-menu-commit", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:ship-menu-commit").Props.Disabled })
	app.Press("id:ship-menu-commit")
	app.WaitFor("id:ship-commit-msg", 5*time.Second)
	app.WaitFor("id:ship-commit-generate", 3*time.Second)
	app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
	app.Settle()
	app.Screenshot("ai-metadata/after-diff-commit")
	app.Key("escape")
	app.WaitForGone("id:ship-commit-dialog", 3*time.Second)

	// 2. Ship's Create PR… opens the git pane's pull request form with the Generate button; the demo branch moves off the default branch and is pushed to an origin first, since a change request needs a remote.
	app.Press("id:git-new-branch-btn")
	app.Type("id:git-new-branch-input", "feat/metadata")
	app.Key("enter")
	app.WaitFor(`id:git-branch-select >> text:"feat/metadata"`, 5*time.Second)
	cwd := fixture.DemoWorkspaceCwd(t, d)
	origin := filepath.Join(t.TempDir(), "origin.git")
	fixture.RunGitT(t, cwd, "init", "--bare", "-b", "main", origin)
	fixture.RunGitT(t, cwd, "remote", "add", "origin", origin)
	fixture.RunGitT(t, cwd, "push", "-q", "-u", "origin", "feat/metadata")
	fixture.ShowDocument(app, "diff")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:ship-menu")
	app.WaitFor("id:ship-menu-create-pr", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:ship-menu-create-pr").Props.Disabled })
	app.Press("id:ship-menu-create-pr")
	app.WaitFor("id:git-pr-title", 3*time.Second)
	app.WaitFor("id:git-pr-generate", 3*time.Second)
	app.WaitFor("id:git-pr-submit", 3*time.Second)
	app.Settle()
	app.Screenshot("ai-metadata/after-git-pr-form")

	// 3. Settings -> Providers -> Metadata generation: Manual mode reveals the model picker; instructions persist to the daemon config.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "models")
	app.ScrollIntoView("id:settings-metadata-instructions-save")
	app.WaitFor("id:settings-metadata-mode", 3*time.Second)
	app.Press("id:settings-metadata-mode")
	app.Press("id:settings-metadata-mode-1")
	app.WaitFor("id:settings-metadata-model", 3*time.Second)
	app.Type("id:settings-metadata-instructions", "Use Conventional Commits.")
	app.Press("id:settings-metadata-instructions-save")

	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	var (
		lastInstr string
		lastErr   error
	)
	if !fixture.Poll(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(ctx)
		lastErr = err
		if err != nil {
			return false
		}
		lastInstr = cfg.MetadataGeneration.Instructions
		return lastInstr == "Use Conventional Commits."
	}) {
		t.Fatalf("instructions were not saved: %q, %v", lastInstr, lastErr)
	}
	app.ScrollIntoView("id:settings-metadata-instructions-save")
	app.Settle()
	app.Screenshot("ai-metadata/after-settings-metadata")
}
