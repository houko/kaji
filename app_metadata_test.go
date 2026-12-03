//go:build !js

package main

import (
	"context"
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/client"
)

// TestKajiAIMetadataVisual covers the metadata generation surfaces: the generate button beside the diff commit box, the pull request drafting button, and the Metadata generation settings section.
func TestKajiAIMetadataVisual(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Diff commit row: a blank message is allowed (the daemon drafts it) and a sparkle button drafts one on demand.
	app.Press("id:tab-diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:diff-commit-msg", 5*time.Second)
	app.WaitFor("id:diff-commit-generate", 3*time.Second)
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer", 5*time.Second)
	app.Settle()
	app.Screenshot("ai-metadata/after-diff-commit")

	// 2. Git pane pull request form with the Generate button.
	app.Press("id:tab-git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:git-create-pr-toggle")
	app.WaitFor("id:git-pr-title", 3*time.Second)
	app.WaitFor("id:git-pr-generate", 3*time.Second)
	app.WaitFor("id:git-pr-submit", 3*time.Second)
	app.Settle()
	app.Screenshot("ai-metadata/after-git-pr-form")

	// 3. Settings -> Providers -> Metadata generation: Manual mode reveals the model picker; instructions persist to the daemon config.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-providers")
	app.WaitFor("id:provider-row-claude", 3*time.Second)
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
	deadline := time.Now().Add(5 * time.Second)
	for {
		cfg, err := cl.GetDaemonConfig(ctx)
		if err == nil && cfg.MetadataGeneration.Instructions == "Use Conventional Commits." {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("instructions were not saved: %+v, %v", cfg.MetadataGeneration, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	app.ScrollIntoView("id:settings-metadata-instructions-save")
	app.Settle()
	app.Screenshot("ai-metadata/after-settings-metadata")
}
