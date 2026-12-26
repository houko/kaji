//go:build !js

package settings

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// FirstRunLanguage: a fresh install opens the wizard over the campus map without waiting for the tools, in Simplified Chinese until the user picks a language. Each pick switches the wizard at once, and the company step then writes in the language picked, with System following the owner's language.
func FirstRunLanguage(t *testing.T) {
	// The owner's language is English here, set apart from the Simplified Chinese the wizard opens in, so System is seen to follow it; under -target the machine's own language would otherwise decide, which may be Chinese.
	app := fixture.StartShellTestApp(t, state.BootOptions{}, nsgotest.Storage(map[string]string{}), nsgotest.Locale("en"))
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 10*time.Second)
	if app.Exists("id:campus-desk") {
		t.Fatal("a fresh install opened the tools under the wizard")
	}
	app.WaitFor("id:onboarding-dialog >> text:选择语言", 3*time.Second)
	app.Press("id:onboarding-language-en")
	app.WaitFor("id:onboarding-dialog >> text:Choose your language", 3*time.Second)
	app.Press("id:onboarding-language-ja")
	app.WaitFor("id:onboarding-dialog >> text:言語を選ぶ", 3*time.Second)
	app.Settle()
	app.Screenshot("onboarding/language-ja")

	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.WaitFor("id:onboarding-work-language >> text:日本語", 3*time.Second)

	app.Press("id:onboarding-back")
	app.Press("id:onboarding-language-system")
	app.WaitFor("id:onboarding-dialog >> text:Choose your language", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-work-language >> text:Your language", 3*time.Second)
}

// FirstRunCompany: the company step offers the four company types, floors and specialists per room with the headcount they staff, and an optional budget. A budget it cannot use keeps the user on the step and saves nothing; Next saves the company and the typed limits to the host.
func FirstRunCompany(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.WaitFor("text:Step 2 of 6", 3*time.Second)
	for _, kind := range protocol.StudioKinds {
		app.WaitFor("id:onboarding-kind-"+kind, 3*time.Second)
	}
	app.WaitFor("id:onboarding-headcount >> text:200 people", 3*time.Second)
	app.Press("id:onboarding-kind-software")
	app.Press("id:onboarding-floors-2")
	app.Press("id:onboarding-hires-1")
	app.WaitFor("id:onboarding-headcount >> text:40 people", 3*time.Second)
	app.Settle()
	app.Screenshot("onboarding/company")

	app.Type("id:onboarding-monthly-budget", "1.234")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-company >> text:Invalid budget or team sizes", 3*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 0 {
		t.Fatalf("a refused step saved the company: %+v", p)
	}

	app.Clear("id:onboarding-monthly-budget")
	app.Type("id:onboarding-monthly-budget", "25")
	app.Type("id:onboarding-daily-turns", "100")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 5*time.Second)
	p, limits := fixture.StudioCompany(t, d)
	if p.Revision != 1 || p.Kind != protocol.StudioKindSoftware || p.Floors != 2 || p.Hires != 1 || p.Seats != 1 || p.Language != "en" {
		t.Fatalf("the company step saved %+v", p)
	}
	if limits.MonthlyUSD != 25 || limits.DailyTurns != 100 {
		t.Fatalf("the company step saved limits %+v", limits)
	}

	// Editing our own save uses its new revision, without a false conflict.
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.Press("id:onboarding-floors-3")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 5*time.Second)
	if p, limits := fixture.StudioCompany(t, d); p.Revision != 2 || p.Floors != 3 || limits.MonthlyUSD != 25 || limits.DailyTurns != 100 {
		t.Fatalf("editing the saved company lost changes: %+v, %+v", p, limits)
	}

	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-company", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:theme-picker", 3*time.Second)
	if p, current := fixture.StudioCompany(t, d); p.Revision != 2 || current.Revision != limits.Revision {
		t.Fatalf("revisiting an unchanged step wrote the company or limits: %+v, %+v", p, current)
	}

	// Back on the saved company, Skip leaves it as it is.
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.Press("id:onboarding-skip")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 2 || p.Kind != protocol.StudioKindSoftware {
		t.Fatalf("Skip replaced the saved company: %+v", p)
	}
}

// FirstRunAgent exercises a failed install and an executable that cannot authenticate or serve a request. No real account or package manager is used.
func FirstRunAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX executables")
	}
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	if err := os.Symlink("/bin/sh", filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	// The daemon adds the usual folders of command line tools to PATH, so without this one a real npm installs a real Codex.
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := fixture.StartTestDaemon(t)
	// A daemon that starts adds the usual folders of command line tools to PATH. An npm in one of them would really install Codex on this computer.
	t.Setenv("PATH", bin)
	fixture.SetUpCompany(t, d)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	for _, page := range []string{"onboarding-languages", "theme-picker"} {
		app.WaitFor("id:"+page, 5*time.Second)
		app.Press("id:onboarding-next")
	}
	app.WaitFor("id:onboarding-provider-codex", 5*time.Second)
	app.Press("id:onboarding-provider-codex")
	app.WaitFor("id:onboarding-agent-install", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("onboarding/agent-install")
	app.Press("id:onboarding-agent-install")
	app.WaitFor("id:onboarding-agent-result >> text:/Installation failed/", 5*time.Second)
	if err := os.Symlink("/usr/bin/false", filepath.Join(bin, "codex")); err != nil {
		t.Fatal(err)
	}
	app.Press("id:onboarding-agent-recheck")
	app.WaitFor("id:onboarding-agent-login", 5*time.Second)
	app.Press("id:onboarding-agent-model")
	app.WaitFor("id:onboarding-model-gpt-6.3-astra", 3*time.Second)
	app.Press("id:onboarding-model-gpt-6.3-astra")
	app.WaitForGone("id:onboarding-model-gpt-6.3-astra", 3*time.Second)
	app.Settle()
	app.Screenshot("onboarding/agent-model")
	app.Press("id:onboarding-agent-auth-status")
	app.WaitFor("text:/Sign-in could not be confirmed/", 5*time.Second)
	app.Press("id:onboarding-agent-login")
	app.WaitFor("text:/Sign-in could not be confirmed/", 5*time.Second)
	app.Press("id:onboarding-agent-verify")
	app.WaitFor("id:onboarding-agent-result >> text:/No response/", 10*time.Second)
	app.Press("id:onboarding-agent-model")
	app.Press("id:onboarding-model-gpt-6-luna")
	app.WaitForGone("id:onboarding-agent-result", 3*time.Second)
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-provider-codex", 3*time.Second)
	app.Press("id:onboarding-provider-codex")
	app.WaitFor("id:onboarding-agent-verify", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-add-project", 5*time.Second)
	app.Press("id:onboarding-add-project")
	app.WaitFor("id:add-project-path", 3*time.Second)
	app.Type("id:add-project-path", t.TempDir())
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-dialog", 5*time.Second)
	app.WaitFor("id:onboarding-project", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-summary >> id:home-config-face >> text:/GPT-6-Luna/", 5*time.Second)
	// Read through a second connected client, then push its model selection into the open first-task form.
	other := fixture.DialTestDaemon(t, d)
	app.WaitUntil(5*time.Second, func() bool {
		prefs, err := other.SessionPreferences(t.Context())
		return err == nil && prefs.Provider == "codex" && prefs.ProviderPreferences["codex"].Model == "gpt-6-luna"
	})
	model := "gpt-6.3-astra"
	if _, err := other.UpdateSessionPreferences(t.Context(), protocol.SessionPreferenceChange{Provider: "codex", Model: &model}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:onboarding-summary >> id:home-config-face >> text:/GPT-6.3-Astra/", 5*time.Second)
}

func FirstRunTools(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	app.WaitFor("id:onboarding-languages", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:theme-picker", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-open-providers", 5*time.Second)
	app.Press("id:onboarding-open-providers")
	app.WaitFor("id:onboarding-dialog >> id:provider-row-claude", 5*time.Second)
	app.Press("id:provider-detail-claude")
	app.WaitFor("id:provider-detail-dialog >> id:provider-enabled-switch", 3*time.Second)
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-provider-demo", 5*time.Second)
	app.Press("id:onboarding-provider-demo")
	app.Press("id:onboarding-refresh-providers")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-add-project", 3*time.Second)
	app.Press("id:onboarding-add-project")
	app.WaitFor("id:add-project-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("onboarding/folder")
	app.Press("id:add-project-tab-new-folder")
	app.Type("id:add-project-parent", t.TempDir())
	app.Type("id:add-project-name", "FirstProject")
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-dialog", 5*time.Second)
	app.WaitFor("id:onboarding-project >> text:FirstProject", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-summary >> text:FirstProject", 3*time.Second)
	app.WaitFor("id:onboarding-summary >> id:home-config-face >> text:/Kaji Demo Agent/", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("onboarding/first-task")
	app.Press("id:onboarding-pair")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.Press("id:pair-device-close")
	app.WaitForGone("id:pair-device-dialog", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)
	app.WaitFor("id:home-surface >> text:FirstProject", 5*time.Second)
	app.WaitFor("id:home-config-face >> text:/Demo/", 3*time.Second)
}

// FirstRunTask exercises the whole journey against a fresh host, including the response in the selected session's timeline.
func FirstRunTask(t *testing.T, sample bool) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d := fixture.StartTestDaemon(t)
	cl := fixture.DialTestDaemon(t, d)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	for _, page := range []string{"onboarding-languages", "onboarding-company", "theme-picker"} {
		app.WaitFor("id:"+page, 8*time.Second)
		app.Press("id:onboarding-next")
	}
	app.WaitFor("id:onboarding-provider-demo", 5*time.Second)
	if !sample {
		app.Press("id:onboarding-provider-demo")
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-add-project", 5*time.Second)
	var dir string
	if !sample {
		dir = t.TempDir()
		app.Press("id:onboarding-add-project")
		app.WaitFor("id:add-project-path", 3*time.Second)
		app.Type("id:add-project-path", dir)
		app.Press("id:add-project-submit")
		app.WaitForGone("id:add-project-dialog", 5*time.Second)
		app.WaitFor("id:onboarding-project", 5*time.Second)
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-summary", 5*time.Second)
	prompt := "Inspect the demo workspace and summarize the files."
	if sample {
		app.Press("id:onboarding-run-demo")
	} else {
		prompt = "Read the project and report its purpose"
		app.WaitFor("id:onboarding-task", 3*time.Second)
		if app.Enabled("id:onboarding-run-task") {
			t.Fatal("an empty task can be sent")
		}
		app.Press("id:onboarding-example")
		if !app.Enabled("id:onboarding-run-task") || app.Enabled("id:onboarding-example") {
			t.Fatal("the example should fill the draft exactly once without sending it")
		}
		app.Clear("id:onboarding-task")
		app.Type("id:onboarding-task", prompt)
		app.Press("id:onboarding-back")
		app.WaitFor("id:onboarding-project", 3*time.Second)
		app.Press("id:onboarding-next")
		app.WaitFor("id:onboarding-task", 3*time.Second)
		app.Press("id:onboarding-run-task")
	}
	// The wizard glides away on the app's clock. A wait has only so much of it, which the scene behind the wizard can use up on a fast computer before the daemon has made the workspace, so that gets a wait of its own.
	app.WaitFor("id:workspace-surface", 10*time.Second)
	app.WaitForGone("id:onboarding-dialog", 10*time.Second)
	app.WaitFor("text:Analysis for", 10*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	spaces, err := cl.ListWorkspaces(ctx, true)
	if err != nil || len(spaces) != 1 {
		t.Fatalf("first task workspaces = %d, err = %v", len(spaces), err)
	}
	if sample {
		if spaces[0].Title != "kaji-demo" {
			t.Fatalf("demo ran outside its sample workspace: %s", spaces[0].Title)
		}
	} else {
		want, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := filepath.EvalSymlinks(spaces[0].Cwd)
		if err != nil || got != want {
			t.Fatalf("task directory = %q, want %q, err = %v", got, want, err)
		}
	}
	var sessionID string
	app.WaitUntil(8*time.Second, func() bool {
		sessions, err := cl.ListSessions(ctx, spaces[0].ID, false)
		if err != nil || len(sessions) != 1 || sessions[0].Provider != "demo" {
			t.Fatalf("expected one demo agent, got %d, err = %v", len(sessions), err)
		}
		sessionID = sessions[0].ID
		return sessions[0].Status == protocol.SessionStatusIdle
	})
	page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	sent, answered := 0, false
	for _, row := range page.Rows {
		switch row.Item.Type {
		case protocol.TimelineUserMessage:
			sent++
			if row.Item.Text != prompt {
				t.Fatalf("sent %q, want %q", row.Item.Text, prompt)
			}
		case protocol.TimelineAssistantMessage:
			answered = answered || strings.Contains(row.Item.Text, prompt)
		}
	}
	if sent != 1 || !answered {
		t.Fatalf("timeline has %d prompts, answered = %v", sent, answered)
	}
}

// FirstRunOnPhone: a phone that pairs with a computer lands on the control room in the system's language, whatever page the last launch ended on, with neither the wizard nor the release notes over it.
func FirstRunOnPhone(t *testing.T) {
	for _, last := range []string{"", string(state.NavBotHub), string(state.NavSettings)} {
		t.Run("after "+last, func(t *testing.T) {
			storage := map[string]string{}
			if last != "" {
				storage["kaji.activeNav"] = `{"version":0,"value":"` + last + `"}`
			}
			d := fixture.StartTestDaemon(t)
			app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Locale("ja"), nsgotest.Storage(storage))
			app.WaitFor("id:tab-control >> text:管制室", 10*time.Second)
			app.WaitFor("id:control-room-surface", 5*time.Second)
			app.Settle()
			for _, over := range []string{"id:onboarding-dialog", "id:changelog-dialog"} {
				if app.Exists(over) {
					t.Fatalf("%s covers a phone's first launch", over)
				}
			}
		})
	}
}

// FirstRunCompanyNarrow: the company step fits a window as narrow as a phone, where the cards stack, and saves from there too.
func FirstRunCompanyNarrow(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, nsgotest.Size(390, 844))
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.Press("id:onboarding-kind-content")
	app.Press("id:onboarding-floors-1")
	app.Press("id:onboarding-hires-2")
	app.WaitFor("id:onboarding-headcount >> text:30 people", 3*time.Second)
	if game, content := app.Find("id:onboarding-kind-game").WindowFrame(), app.Find("id:onboarding-kind-content").WindowFrame(); game.Size.Width > 390 || content.Origin.Y <= game.Origin.Y {
		t.Fatalf("the company cards did not stack in a narrow window: game %+v, content %+v", game, content)
	}
	app.Settle()
	app.Screenshot("onboarding/company-narrow")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Kind != protocol.StudioKindContent || p.Floors != 1 || p.Hires != 2 {
		t.Fatalf("the narrow window saved %+v", p)
	}
}

// ExistingUserCompany: a client that finished onboarding before, connecting to a host that never set up its company, gets the company step alone ahead of What's New. The host's refusal to close a floor someone works on shows on the step and keeps it open; the saved company never asks again.
func ExistingUserCompany(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fixture.DialTestDaemon(t, d).Employ(ctx, protocol.StudioEmployee{Level: 4, Room: "engineering", Name: "Kai", Skill: "Release testing", Seat: 1}); err != nil {
		t.Fatal(err)
	}
	storage := map[string]string{
		"kaji.onboardingCompleted": `{"version":0,"value":true}`,
		"kaji.lastSeenRelease":     `{"version":0,"value":"0.0.1"}`,
	}
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, fixture.EnglishStorage(storage))
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 5*time.Second)
	app.WaitFor("id:onboarding-dialog >> text:Set up your company", 3*time.Second)
	if app.Exists("id:onboarding-back") || app.Exists("id:changelog-dialog") || app.Exists("text:Step 1 of 1") {
		t.Fatal("the company setup for an existing client is not a single step on its own")
	}
	app.WaitFor("id:onboarding-next >> text:Finish", 3*time.Second)

	app.Press("id:onboarding-floors-2")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-company >> text:/Kai works on 5F/", 5*time.Second)
	if !app.Exists("id:onboarding-dialog") {
		t.Fatal("a refused company closed the wizard")
	}
	app.Settle()
	app.Screenshot("onboarding/existing-refused")

	app.Press("id:onboarding-floors-5")
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-dialog", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 1 || p.Floors != 5 {
		t.Fatalf("the company setup saved %+v", p)
	}
	// The release notes the client has not seen follow once the company is set up.
	app.WaitFor("id:changelog-dialog", 5*time.Second)
}

// SecondClientSkipsCompany: a fresh client on a host another client already set up goes from its language straight to its own appearance.
func SecondClientSkipsCompany(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 5*time.Second)
	app.WaitFor("text:Step 1 of 5", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 3*time.Second)
	if app.Exists("id:onboarding-company") {
		t.Fatal("a second client was asked to set up a company the host already has")
	}
}

// FirstRunCompanyConflict: a company another client saves while the wizard is open is not overwritten. Next shows the host's refusal and the company it now has, and the next Next saves on top of that company.
func FirstRunCompanyConflict(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.WaitFor("id:onboarding-headcount >> text:200 people", 3*time.Second)
	other := protocol.DefaultStudioProfile()
	other.Kind, other.Floors = protocol.StudioKindSoftware, 3
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fixture.DialTestDaemon(t, d).SetStudioProfile(ctx, other); err != nil {
		t.Fatal(err)
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-company >> text:/profile changed/", 5*time.Second)
	app.WaitFor("id:onboarding-headcount >> text:120 people", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 1 || p.Kind != protocol.StudioKindSoftware || p.Floors != 3 {
		t.Fatalf("the wizard overwrote the other client's company: %+v", p)
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 2 || p.Kind != protocol.StudioKindSoftware || p.Floors != 3 {
		t.Fatalf("the retry saved %+v", p)
	}
}

// CompanyOnNewHost: a client whose first host has its company, switching in the same session to a host that never set one up, gets that host's company step alone, and the step saves to the new host only.
func CompanyOnNewHost(t *testing.T) {
	first := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, first)
	fresh := fixture.StartTestDaemon(t)
	storage := map[string]string{
		"kaji.onboardingCompleted": `{"version":0,"value":true}`,
		"kaji.lastSeenRelease":     fmt.Sprintf(`{"version":0,"value":%q}`, changelog.Latest()),
		"kaji.keymapNoticeSeen":    `{"version":0,"value":true}`,
	}
	app := fixture.StartShellTestAppOn(t, first, state.BootOptions{}, fixture.EnglishStorage(storage))
	app.WaitFor("id:home-surface", 8*time.Second)
	app.Advance(time.Second)
	if app.Exists("id:onboarding-dialog") {
		t.Fatal("a host with a company asked for one")
	}
	fixture.OpenFromMore(app, "nav-more-add-host")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-name", "Fresh Server")
	app.Type("id:add-host-url", fresh.WSURL())
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 5*time.Second)
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 10*time.Second)
	if app.Exists("id:onboarding-back") || app.Exists("id:onboarding-languages") {
		t.Fatal("the new host's setup is not the company step alone")
	}
	app.Press("id:onboarding-kind-content")
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-dialog", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, fresh); p.Revision != 1 || p.Kind != protocol.StudioKindContent {
		t.Fatalf("the new host saved %+v", p)
	}
	if p, _ := fixture.StudioCompany(t, first); p.Revision != 1 || p.Kind != protocol.StudioKindGame {
		t.Fatalf("the first host's company changed: %+v", p)
	}
}
