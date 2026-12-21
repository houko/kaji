//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TaskFamily(t *testing.T) {
	app, cl, root := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	const wait = 6 * time.Second
	if app.Exists("id:task-family") {
		t.Fatal("empty navigator")
	}
	create := func(title string) string {
		t.Helper()
		child, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: root.WorkspaceID, Cwd: root.Cwd, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: root.ID, Title: title}})
		if err != nil {
			t.Fatal(err)
		}
		return child.ID
	}
	app.Type("id:agent-composer", "Keep the release draft")
	tests := create("Verify the build")
	notes := create("Review release notes")
	row := func(id string) string { return "id:task-row-agent-" + id }
	app.WaitFor("id:task-group-working >> "+row(notes), wait)
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: notes, Text: "Summarize the release notes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, notes, 10000); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: tests, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:permission-card", wait)
	app.WaitFor("id:task-group-working >> "+row(tests), wait)
	app.WaitFor("id:task-group-completed >> "+row(notes), wait)
	app.Settle()
	app.Screenshot("task-family/01-main")
	app.WaitForGone("id:agent-tab-"+notes, wait)
	app.Key("mod+b")
	app.WaitForGone("id:task-family", wait)
	app.WaitFor("id:agent-tab-"+notes, wait)
	app.Key("mod+b")
	app.WaitFor(row(notes), wait)
	app.Press("id:task-toggle-completed")
	app.WaitForGone(row(notes), wait)
	app.Press(row(tests))
	app.WaitFor("id:subagent-parent-callout", wait)
	app.WaitFor("id:agent-tab-"+tests, wait)
	if app.Exists(row(notes)) {
		t.Fatal("switch reset the collapsed group")
	}
	app.Press("id:task-toggle-completed")
	app.WaitFor(row(notes), wait)
	app.Press(row(notes))
	app.WaitFor("id:task-split-agent-"+tests, wait)
	app.Press("id:task-split-agent-" + tests)
	app.WaitFor("id:agent-split-title", wait)
	app.WaitUntil(wait, func() bool { return app.Find("id:agent-split-title").Text == "Verify the build" })
	app.Settle()
	bar := app.Find("id:subagent-parent-callout").WindowFrame()
	detach := app.Find("id:subagent-parent-detach").WindowFrame()
	if detach.Origin.X+detach.Size.Width > bar.Origin.X+bar.Size.Width {
		t.Fatalf("detach action escaped the parent bar: %v, %v", detach, bar)
	}
	app.Screenshot("task-family/02-siblings")
	app.Press("id:agent-split-ungroup")
	app.WaitForGone("id:pane-agent-split", wait)
	app.Press("id:task-row-main")
	app.WaitForGone("id:subagent-parent-callout", wait)
	app.WaitUntil(wait, func() bool { return app.Find("id:agent-composer-input").Text == "Keep the release draft" })
	app.Press("id:perm-allow-once")
	app.WaitForGone("id:permission-card", wait)
	app.WaitFor("id:task-group-completed >> "+row(tests), 10*time.Second)
	app.WaitForGone("id:task-toggle-working", wait)
	if _, err := cl.ArchiveFinishedSubagents(ctx, root.ID); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone("id:task-family", wait)
}
