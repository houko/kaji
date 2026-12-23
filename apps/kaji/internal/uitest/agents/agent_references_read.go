//go:build !js

package agents

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentReferences covers referencing other agents from the composer: an archived agent in the @ suggestions with its badge, a pasted agent link that becomes a mention chip, the sidebar row menu, and dragging a sidebar row onto the composer.
func AgentReferences(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// Short neutral paths keep the machine's temp directory out of screenshots.
	workspace := func(title, agentTitle string) protocol.CreateWorkspaceResponse {
		t.Helper()
		dir, err := os.MkdirTemp("/tmp", "agent-refs-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title, InitialAgent: &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: agentTitle}})
		if err != nil || res.Agent == nil {
			t.Fatalf("create workspace %s: %v", title, err)
		}
		return res
	}
	research := workspace("Research", "Cache research")
	if _, err := cl.ArchiveAgent(ctx, research.Agent.ID, true); err != nil {
		t.Fatal(err)
	}
	payments := workspace("Payments", "Payments audit")
	docs := workspace("Docs", "Docs update")
	app.WaitFor("id:ws-row-"+docs.Workspace.ID, 5*time.Second)
	app.WaitFor("id:chat-more", 3*time.Second)

	composerText := func() string { return app.Find("id:agent-composer-input").Text }
	waitComposer := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return composerText() == want })
		if got := composerText(); got != want {
			t.Fatalf("composer = %q, want %q", got, want)
		}
	}
	chips := func() int { return len(app.Query("id:composer-context-attachment-agent_ref")) }

	// 1. The @ suggestions offer archived agents, marked as archived.
	app.Type("id:agent-composer", "@Cache")
	app.WaitFor("text:@Cache research", 3*time.Second)
	app.WaitFor("text:Archived · Research", 3*time.Second)
	app.Settle()
	app.Screenshot("agent-references/01-archived-suggestion")
	app.Press("text:@Cache research")
	waitComposer(state.AgentMention(research.Agent.ID) + " ")
	app.WaitUntil(3*time.Second, func() bool { return chips() == 1 })

	// 2. A pasted agent link becomes a mention and a chip. A target delivers no synthetic paste, so there the link is typed, and becomes a mention at the space after it.
	link := state.BuildAgentDeepLink(cl.ServerInfo().ServerID, payments.Agent.ID)
	if nsgotest.Target() == "" {
		app.Paste("id:agent-composer-input", core.PasteEvent{Text: link})
		waitComposer(state.AgentMention(research.Agent.ID) + " " + state.AgentMention(payments.Agent.ID))
	} else {
		app.Type("id:agent-composer", link+" ")
		waitComposer(state.AgentMention(research.Agent.ID) + " " + state.AgentMention(payments.Agent.ID) + " ")
	}
	app.WaitUntil(3*time.Second, func() bool { return chips() == 2 })
	app.WaitFor("text:@Payments audit", 3*time.Second)
	app.Settle()
	app.Screenshot("agent-references/02-pasted-link")

	// 3. The sidebar row menu references the row's agent or copies its link.
	app.RightClick("id:ws-row-" + docs.Workspace.ID)
	app.WaitFor("id:ws-menu-reference-"+docs.Workspace.ID, 3*time.Second)
	app.WaitFor("id:ws-menu-copy-agent-link-"+docs.Workspace.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("agent-references/03-row-menu")
	app.Press("id:ws-menu-copy-agent-link-" + docs.Workspace.ID)
	app.WaitFor("text:Agent link copied", 3*time.Second)

	// 4. Dragging a sidebar row onto the composer mentions the row's agent.
	app.DragTo("id:ws-drag-"+docs.Workspace.ID, "id:composer-drop")
	app.WaitUntil(3*time.Second, func() bool { return strings.Contains(composerText(), state.AgentMention(docs.Agent.ID)) })
	if !strings.Contains(composerText(), state.AgentMention(docs.Agent.ID)) {
		t.Fatalf("composer = %q, want the dragged agent's mention", composerText())
	}
	app.WaitUntil(3*time.Second, func() bool { return chips() == 3 })
	app.WaitFor("text:@Docs update", 3*time.Second)
	if !app.Exists("id:chat-more") || !strings.Contains(composerText(), state.AgentMention(payments.Agent.ID)) {
		t.Fatal("the drag changed the agent on screen")
	}
	app.Settle()
	app.Screenshot("agent-references/04-dragged-row")
}
