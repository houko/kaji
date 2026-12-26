//go:build !js

package hosts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SettingsFollowHost switches between two hosts with Settings open: every field shows the host it belongs to, what was typed for one is not saved on the other, a save changes only the fields that were edited, and a host that does not answer shows no values, or the last ones without letting them be changed.
func SettingsFollowHost(t *testing.T) {
	// Skills are installed below it.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	setUp := func(cl *client.Client, language, instructions string) {
		t.Helper()
		cfg, err := cl.GetDaemonConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		cfg.Speech.Language, cfg.AutoCompact.Instructions, cfg.UsageLimitAutoResume = language, instructions, true
		if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	saved := func(cl *client.Client) protocol.DaemonConfig {
		t.Helper()
		cfg, err := cl.GetDaemonConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	local, remote := fixture.StartTestDaemon(t), startRemoteHost(t, "billing-api")
	localCl, remoteCl := fixture.DialTestDaemon(t, local), fixture.DialTestDaemon(t, remote)
	setUp(localCl, "en", "Keep file paths")
	setUp(remoteCl, "ja", "Keep test names")
	if _, err := localCl.SetKeepAwake(t.Context(), protocol.KeepAwakeSession); err != nil {
		t.Fatal(err)
	}
	installSkill(t, localCl)
	if _, err := localCl.CreateMCPClient(t.Context(), protocol.CreateMCPClientRequest{Name: "Release agent"}); err != nil {
		t.Fatal(err)
	}
	principals, err := localCl.ListPrincipals(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	agent := slices.IndexFunc(principals, func(p protocol.AccessPrincipal) bool { return p.Name == "Release agent" })
	if agent < 0 {
		t.Fatal("the outside agent has no access")
	}
	revoke := "id:access-revoke-" + principals[agent].ID
	profile, err := localCl.SaveProfile(t.Context(), protocol.SessionProfile{Name: "Reviewer", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: st}
	}, fixture.FocusingViews(), nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	// Until the host's config is read, a dash stands where a field goes.
	connected := func(host string) {
		t.Helper()
		fixture.WaitState(t, app, 10*time.Second, func() bool {
			return st.ActiveHostID.Get() == host && st.ConnStatus.Get() == "connected" && st.ConfigKnown()
		})
	}
	connected("local")
	app.Post(func() {
		if err := st.AddHostFromPairing(remote.WSURL(), "Build Server"); err != nil {
			t.Error(err)
		}
	})
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ActiveHostID.Get() != "local" && st.ConnStatus.Get() == "connected" })
	other := fixture.ReadState(app, st.ActiveHostID.Get)
	connected(other)
	switchTo := func(host string) {
		t.Helper()
		app.Press("id:settings-host")
		app.WaitFor("id:host-menu-"+host, 3*time.Second)
		app.Press("id:host-menu-" + host)
		app.WaitForGone("id:host-menu-"+host, 3*time.Second)
	}
	behind := func(host string) {
		t.Helper()
		app.Post(func() {
			for _, h := range st.Hosts.GetUntracked() {
				if h.ID == host {
					go st.ConnectHost(h)
				}
			}
		})
		connected(host)
	}
	shows := func(field, want string) {
		t.Helper()
		app.WaitFor("id:"+field, 5*time.Second)
		app.WaitUntil(5*time.Second, func() bool { return app.Find("id:"+field).Text == want })
	}

	// The fields show the host, also after a switch, and what was typed for the other host is gone.
	fixture.OpenSettingsSection(app, state.SettingsVoice)
	app.ScrollIntoView("id:settings-voice-language")
	shows("settings-voice-language", "ja")
	app.Clear("id:settings-voice-language")
	app.Type("id:settings-voice-language", "zh")
	switchTo("local")
	connected("local")
	shows("settings-voice-language", "en")
	switchTo(other)
	connected(other)
	shows("settings-voice-language", "ja")

	// A save leaves alone what was not edited.
	app.Type("id:settings-voice-name", "nova")
	app.Press("id:settings-page-voice >> text:Save")
	app.WaitUntil(8*time.Second, func() bool { return saved(remoteCl).Speech.Voice == "nova" })
	if s := saved(remoteCl).Speech; s.Language != "ja" || s.STTEndpoint != "" || s.VoiceMode != nil {
		t.Fatalf("saving the voice changed another field: %+v", s)
	}
	if s := saved(localCl).Speech; s.Voice != "" || s.Language != "en" {
		t.Fatalf("saving on one host changed the other: %+v", s)
	}

	// A list that could not be saved stays in its field, but not for the other host.
	fixture.SelectSettingsSection(app, state.SettingsDaemon)
	app.ScrollIntoView("id:settings-placement-taints")
	app.Type("id:settings-placement-taints", "not a taint")
	switchTo("local")
	connected("local")
	shows("settings-placement-taints", "")
	switchTo(other)
	connected(other)

	fixture.SelectSettingsSection(app, state.SettingsModels)
	app.ScrollIntoView("id:settings-auto-compact-instructions")
	shows("settings-auto-compact-instructions", "Keep test names")
	switchTo("local")
	connected("local")
	shows("settings-auto-compact-instructions", "Keep file paths")
	was := saved(localCl).AutoCompact.Enabled
	app.Press("id:settings-auto-compact-switch")
	app.WaitUntil(8*time.Second, func() bool { return saved(localCl).AutoCompact.Enabled != was })
	if got := saved(localCl).AutoCompact.Instructions; got != "Keep file paths" {
		t.Fatalf("a switch saved the instructions %q", got)
	}

	// The profile being edited stays with the host it is from.
	fixture.SelectSettingsSection(app, state.SettingsProfiles)
	app.WaitFor("id:profile-edit-"+profile.ID, 5*time.Second)
	app.Press("id:profile-edit-" + profile.ID)
	shows("profile-name-input", "Reviewer")
	app.WaitFor("id:repository-skill-tables", 5*time.Second)
	app.ScrollIntoView("id:repository-skill-tables")
	// The button is at the bottom right, under the toasts, which stay for good with -target.
	fixture.ExpireToasts(app)
	app.Press("id:repository-skill-remove-tables")
	app.WaitFor("id:repository-skill-remove-dialog", 3*time.Second)
	// The question covers the menu, so the other host becomes active behind it. Its button would remove a skill of the same name there.
	behind(other)
	app.WaitForGone("id:repository-skill-remove-dialog", 5*time.Second)
	app.WaitForGone("id:repository-skill-tables", 5*time.Second)
	shows("profile-name-input", "")
	switchTo("local")
	connected("local")
	app.WaitFor("id:repository-skill-tables", 5*time.Second)

	// So does the access of a host, with the question whether to take it away.
	fixture.SelectSettingsSection(app, state.SettingsAccess)
	app.WaitFor(revoke, 5*time.Second)
	app.ScrollIntoView(revoke)
	app.Press(revoke)
	app.WaitFor("id:access-revoke-ask >> text:Release agent", 3*time.Second)
	behind(other)
	app.WaitForGone("id:access-revoke-ask", 5*time.Second)
	app.WaitForGone(revoke, 5*time.Second)
	switchTo("local")
	connected("local")
	app.WaitFor(revoke, 5*time.Second)

	// A host that was not read shows no values and takes no edits, with one line saying why.
	remote.Close()
	fixture.SelectSettingsSection(app, state.SettingsGeneral)
	app.WaitFor("id:settings-automation >> text:/ enabled$/", 5*time.Second)
	switchTo(other)
	app.WaitFor("id:settings-automation >> text:—", 5*time.Second)
	app.Press("id:settings-automation")
	app.WaitFor("id:settings-item-general.usage-limit-auto-resume >> text:—", 3*time.Second)
	if app.Exists("id:settings-usage-limit-auto-resume-switch") {
		t.Fatal("a host whose settings are unknown offers a switch")
	}
	app.WaitFor("id:settings-host-notice >> text:Retry", 20*time.Second)
	app.Settle()
	app.Screenshot("settings-follow-host/01-not-read")
	fixture.SelectSettingsSection(app, state.SettingsDaemon)
	app.WaitFor("id:settings-item-daemon.resource-warnings >> text:—", 5*time.Second)
	if !app.Exists("id:settings-item-daemon.keep-awake >> text:—") {
		t.Fatal("a host whose settings are unknown shows when the one before stays awake")
	}
	fixture.SelectSettingsSection(app, state.SettingsGeneral)

	// One that stops answering keeps its last values, without letting them be changed.
	switchTo("local")
	connected("local")
	app.WaitForGone("id:settings-host-notice", 5*time.Second)
	if !app.Exists("id:settings-usage-limit-auto-resume-switch") {
		app.Press("id:settings-automation")
	}
	app.WaitFor("id:settings-usage-limit-auto-resume-switch", 5*time.Second)
	local.Close()
	app.WaitUntil(10*time.Second, func() bool { return !app.Enabled("id:settings-usage-limit-auto-resume-switch") })
	app.FastForward(10 * time.Second)
	app.WaitFor("id:settings-host-notice >> text:Retry", 20*time.Second)
	if !fixture.ReadState(app, func() bool { return st.DaemonConfig.Get().UsageLimitAutoResume }) || !app.Exists("id:settings-automation >> text:/ enabled$/") {
		t.Fatal("the last known values are gone")
	}
	app.Settle()
	app.Screenshot("settings-follow-host/02-away")
}

// installSkill installs the skill tables of a repository on one host.
func installSkill(t *testing.T, cl *client.Client) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "office-skills")
	file := filepath.Join(repo, "tables", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("---\nname: tables\ndescription: Fill in tables.\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "Start"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@kaji.dev"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	review, err := cl.ReviewRepositorySkills(t.Context(), protocol.RepositorySkillReviewRequest{Source: repo})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.AddRepositorySkills(t.Context(), protocol.RepositorySkillAddRequest{Repository: review.Repository, Commit: review.Commit, Paths: []string{"tables"}}); err != nil {
		t.Fatal(err)
	}
}
