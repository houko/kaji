//go:build !js

package agents

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentProfile starts a new agent from a profile in the composer's menu, applies another profile to that agent, which only takes its model and mode, and checks that the profile form offers no skills.
func AgentProfile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d := fixture.StartTestDaemon(t)
	cl := fixture.DialTestDaemon(t, d)
	var ids []string
	for _, p := range []protocol.AgentProfile{
		{Name: "Release reviewer", Provider: "demo", Model: "kaji-fast", Mode: protocol.AgentModePlan, SystemPrompt: "Review the release notes. Change nothing."},
		{Name: "Bug fixer", Provider: "demo", Model: "kaji-fast", Mode: protocol.AgentModeDefault, SystemPrompt: "Write a failing test first."},
	} {
		saved, err := cl.SaveProfile(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, saved.ID)
	}
	reviewer, fixer := "id:composer-profile-"+ids[0], "id:composer-profile-"+ids[1]
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	app.WaitFor("id:welcome-start-demo", 10*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 8*time.Second)

	openMenu := func() {
		app.Press("id:composer-config")
		app.WaitFor("id:composer-profile", 5*time.Second)
		app.Press("id:composer-profile")
		app.WaitFor(reviewer, 3*time.Second)
	}
	fixture.NewAgentDraft(app)
	app.WaitFor("text:Start a conversation", 5*time.Second)
	openMenu()
	app.WaitFor("id:composer-profile-none", 3*time.Second)
	app.Settle()
	app.Screenshot("agent-profile/new-agent")
	app.Press(reviewer)
	app.WaitFor("id:composer-config-face >> text:/Plan/", 3*time.Second)
	app.Type("id:agent-composer", "Check the notes")
	app.Focus("id:agent-composer-input")
	app.Key("enter")
	app.WaitFor("id:chat-more", 8*time.Second)
	created := func() (out protocol.AgentSnapshot) {
		agents, err := cl.ListAgents(t.Context(), "", true)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range agents {
			if a.ProfileID == ids[0] {
				out = a
			}
		}
		return out
	}
	app.WaitUntil(8*time.Second, func() bool { return created().Status == protocol.AgentStatusIdle })
	if a := created(); a.ProfileName != "Release reviewer" || a.Mode != protocol.AgentModePlan {
		t.Fatalf("agent from the profile = %+v", a)
	}

	// The agent keeps its instructions, so the other profile only changes its model and mode, and the message says so.
	fixture.ExpireToasts(app)
	openMenu()
	if app.Exists("id:composer-profile-none") {
		t.Fatal("an existing agent offers to go without its profile")
	}
	app.Press(fixer)
	app.WaitFor("text:/only reach new agents/", 3*time.Second)
	app.Settle()
	app.Screenshot("agent-profile/existing-agent")
	app.WaitUntil(5*time.Second, func() bool { return created().Mode == protocol.AgentModeDefault })
	if a := created(); a.ProfileName != "Release reviewer" {
		t.Fatalf("applying a profile replaced the one the agent was created from: %+v", a)
	}

	fixture.ExpireToasts(app)
	fixture.OpenSettingsSection(app, "profiles")
	app.WaitFor("id:profile-mcp-input", 3*time.Second)
	app.ScrollIntoView("id:profile-mcp-input")
	app.Settle()
	app.Screenshot("agent-profile/profile-form")
	if app.Exists("id:profile-skill-diff-review") {
		t.Fatal("the profile form offers skills that no agent gets")
	}
}
