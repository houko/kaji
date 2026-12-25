//go:build !js

package sessions

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionProfile starts a new session from a profile in the composer's menu, applies another profile to that session, which only takes its model and mode, and checks that the profile form offers no skills.
func SessionProfile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d := fixture.StartTestDaemon(t)
	cl := fixture.DialTestDaemon(t, d)
	var ids []string
	for _, p := range []protocol.SessionProfile{
		{Name: "Release reviewer", Provider: "demo", Model: "kaji-fast", Mode: protocol.SessionModePlan, SystemPrompt: "Review the release notes. Change nothing."},
		{Name: "Bug fixer", Provider: "demo", Model: "kaji-fast", Mode: protocol.SessionModeDefault, SystemPrompt: "Write a failing test first."},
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
	fixture.NewSessionDraft(app)
	app.WaitFor("text:Start a conversation", 5*time.Second)
	openMenu()
	app.WaitFor("id:composer-profile-none", 3*time.Second)
	app.Settle()
	app.Screenshot("session-profile/new-session")
	app.Press(reviewer)
	app.WaitFor("id:composer-config-face >> text:/Plan/", 3*time.Second)
	app.Type("id:session-composer", "Check the notes")
	app.Focus("id:session-composer-input")
	app.Key("enter")
	app.WaitFor("id:chat-more", 8*time.Second)
	created := func() (out protocol.SessionSnapshot) {
		sessions, err := cl.ListSessions(t.Context(), "", true)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range sessions {
			if a.ProfileID == ids[0] {
				out = a
			}
		}
		return out
	}
	app.WaitUntil(8*time.Second, func() bool { return created().Status == protocol.SessionStatusIdle })
	if a := created(); a.ProfileName != "Release reviewer" || a.Mode != protocol.SessionModePlan {
		t.Fatalf("session from the profile = %+v", a)
	}

	// The session keeps its instructions, so the other profile only changes its model and mode, and the message says so.
	fixture.ExpireToasts(app)
	openMenu()
	if app.Exists("id:composer-profile-none") {
		t.Fatal("an existing session offers to go without its profile")
	}
	app.Press(fixer)
	app.WaitFor("text:/only reach new sessions/", 3*time.Second)
	app.Settle()
	app.Screenshot("session-profile/existing-session")
	app.WaitUntil(5*time.Second, func() bool { return created().Mode == protocol.SessionModeDefault })
	if a := created(); a.ProfileName != "Release reviewer" {
		t.Fatalf("applying a profile replaced the one the session was created from: %+v", a)
	}

	fixture.ExpireToasts(app)
	fixture.OpenSettingsSection(app, "profiles")
	app.WaitFor("id:profile-mcp-input", 3*time.Second)
	app.ScrollIntoView("id:profile-mcp-input")
	app.Settle()
	app.Screenshot("session-profile/profile-form")
	if app.Exists("id:profile-skill-diff-review") {
		t.Fatal("the profile form offers skills that no session gets")
	}
}
