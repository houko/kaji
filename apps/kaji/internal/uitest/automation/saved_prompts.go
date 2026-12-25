//go:build !js

package automation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SavedPromptsVisualAcceptance covers saved prompts: the composer suggests them, one with fields opens the form sheet and inserts the rendered text, which sends; one without fields renders straight into the draft; /review starts a review session from the built-in review prompt; the send menu lists them; a stashed prompt can be saved as one; and Settings > Prompts edits a built-in prompt into this host's copy and resets it.
func SavedPromptsVisualAcceptance(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	for _, p := range []protocol.SavedPrompt{
		{
			Name:        "release-notes",
			Title:       "Draft release notes",
			Description: "Summarize the branch for a release",
			Body:        "Draft {{tone}} release notes for version {{version}}.{{#if breaking}} Call out the breaking changes first.{{/if}}",
			Fields: []protocol.PromptField{
				{Name: "version", Label: "Version", Required: true},
				{Name: "tone", Label: "Tone", Type: protocol.PromptFieldSelect, Options: []string{"concise", "detailed"}, Default: "concise"},
				{Name: "breaking", Label: "Breaking changes", Type: protocol.PromptFieldBool},
			},
		},
		{Name: "status-check", Title: "Status check", Body: "Report where the work in {{workspace}} stands."},
	} {
		if _, err := cl.UpsertPrompt(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	composerText := func() string { return app.Find("id:session-composer-input").Text }
	idle := func() bool {
		sessions, err := cl.ListSessions(ctx, "", false)
		if err != nil {
			return false
		}
		for _, a := range sessions {
			if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
				return false
			}
		}
		return true
	}
	app.WaitUntil(10*time.Second, idle)

	// 1. The composer suggests saved prompts after "/"; one with fields opens the form sheet.
	app.Type("id:session-composer", "/release")
	app.WaitFor("text:/release-notes", 5*time.Second)
	app.Settle()
	app.Screenshot("saved-prompts/01-composer-suggestion")
	app.Press("text:/release-notes")
	app.WaitFor("id:prompt-form-dialog", 3*time.Second)
	if strings.Contains(composerText(), "@prompt:") {
		t.Fatalf("the prompt token stayed in the draft: %q", composerText())
	}
	app.Type("id:prompt-form-field-version", "2.4.0")
	app.Press("id:prompt-form-field-breaking")
	app.Settle()
	app.Screenshot("saved-prompts/02-field-form")
	app.Press("id:prompt-form-submit")
	app.WaitForGone("id:prompt-form-dialog", 3*time.Second)
	const rendered = "Draft concise release notes for version 2.4.0. Call out the breaking changes first."
	app.WaitUntil(5*time.Second, func() bool { return composerText() == rendered })
	if got := composerText(); got != rendered {
		t.Fatalf("composer = %q, want %q", got, rendered)
	}
	app.Focus("id:session-composer-input")
	app.Key("enter")
	app.WaitFor("text:"+rendered+" >> nth=0", 5*time.Second)
	app.WaitUntil(10*time.Second, idle)

	// 2. A prompt without fields renders straight into the draft, built-in variables filled in by the daemon.
	app.Type("id:session-composer", "/status")
	app.WaitFor("text:/status-check", 5*time.Second)
	app.Press("text:/status-check")
	app.WaitUntil(5*time.Second, func() bool { return strings.HasPrefix(composerText(), "Report where the work in ") })
	if got := composerText(); !strings.HasPrefix(got, "Report where the work in ") || strings.Contains(got, "{{") || strings.HasSuffix(got, "in  stands.") {
		t.Fatalf("composer = %q", got)
	}
	app.Clear("id:session-composer")

	// 3. /review starts a review session whose instructions render the built-in review prompt with the argument as the focus; the demo reviewer ends without a verdict.
	app.Type("id:session-composer", "/review the error handling")
	app.Key("enter")
	app.WaitFor("id:review-card", 10*time.Second)
	app.WaitUntil(10*time.Second, idle)
	reviewerPrompt := ""
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range sessions {
		if !protocol.IsReviewSession(a) {
			continue
		}
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: a.ID, Direction: protocol.TimelineDirectionTail, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Rows {
			if r.Item.Type == protocol.TimelineUserMessage {
				reviewerPrompt = r.Item.Text
			}
		}
	}
	if !strings.Contains(reviewerPrompt, "Focus: the error handling") {
		t.Fatalf("reviewer prompt = %q", reviewerPrompt)
	}
	app.Press("id:review-dismiss")
	app.WaitForGone("id:review-card", 5*time.Second)

	// 4. Send's ▾ lists the saved prompts to run.
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-prompt-release-notes", 3*time.Second)
	app.WaitFor("id:composer-prompt-review", 3*time.Second)
	app.Settle()
	app.Screenshot("saved-prompts/03-send-menu")
	app.Press("id:composer-prompt-status-check")
	app.WaitFor("text:/Report where the work in .+ stands\\./ >> nth=0", 5*time.Second)
	app.WaitUntil(10*time.Second, idle)

	// 5. A stashed prompt can become a saved prompt.
	app.Type("id:session-composer", "Find the flaky tests in CI and fix the cause")
	app.Focus("id:session-composer-input")
	app.Key("mod+shift+s")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Text == "" })
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-stash-save-prompt-0", 3*time.Second)
	app.Press("id:composer-stash-save-prompt-0")
	app.WaitFor("id:prompt-editor-dialog", 3*time.Second)
	app.Type("id:prompt-editor-name", "flaky-ci")
	app.Press("id:prompt-editor-save")
	app.WaitForGone("id:prompt-editor-dialog", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		list, err := cl.ListPrompts(ctx, "")
		if err != nil {
			return false
		}
		for _, p := range list.Prompts {
			if p.Name == "flaky-ci" {
				return p.Body == "Find the flaky tests in CI and fix the cause" && p.Scope == protocol.PromptScopeDaemon
			}
		}
		return false
	})

	// 6. Settings > Prompts lists every scope; editing a built-in prompt saves this host's copy, which Reset removes.
	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "prompts")
	app.WaitFor("id:settings-prompt-review", 5*time.Second)
	app.WaitFor("id:settings-prompt-release-notes", 3*time.Second)
	app.Settle()
	app.Screenshot("saved-prompts/04-settings-list")
	app.Press("id:settings-prompt-edit-review")
	app.WaitFor("id:prompt-editor-dialog", 3*time.Second)
	app.Clear("id:prompt-editor-title")
	app.Type("id:prompt-editor-title", "Review with tests")
	app.Settle()
	app.Screenshot("saved-prompts/05-editor")
	app.Press("id:prompt-editor-save")
	app.WaitForGone("id:prompt-editor-dialog", 3*time.Second)
	app.WaitFor("text:Review with tests", 5*time.Second)
	app.WaitFor("id:settings-prompt-delete-review", 3*time.Second)
	list, err := cl.ListPrompts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var review protocol.SavedPrompt
	for _, p := range list.Prompts {
		if p.Name == "review" {
			review = p
		}
	}
	if review.Scope != protocol.PromptScopeDaemon || !review.ShadowsBuiltin() || review.Title != "Review with tests" || len(review.Fields) != 1 {
		t.Fatalf("edited review = %+v", review)
	}
	app.Press("id:settings-prompt-delete-review")
	app.WaitFor("id:prompt-delete-dialog", 3*time.Second)
	app.Press("id:prompt-delete-confirm")
	app.WaitFor("text:Review changes", 5*time.Second)
	app.WaitForGone("id:settings-prompt-delete-review", 3*time.Second)
}
