//go:build !js

package acceptance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AcceptSettings walks every Settings page (except Bots) against a real daemon: each control changes the state it shows, what the daemon keeps reaches the daemon, validation shows and dialogs open and close.
func AcceptSettings(t *testing.T) {
	// One agent is installed, under the home directory, whatever this computer has.
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho '2.1.0 (Claude Code)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", strings.Join([]string{bin, "/usr/bin", "/bin", "/usr/sbin", "/sbin"}, string(os.PathListSeparator)))
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 860), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	app.WaitFor("id:home-surface", 10*time.Second)
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ConnStatus.GetUntracked() == "connected" })
	cfg := func() protocol.DaemonConfig {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	waitCfg := func(what string, ok func(protocol.DaemonConfig) bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for !ok(cfg()) {
			if time.Now().After(deadline) {
				t.Fatalf("daemon config never got %s", what)
			}
			app.Advance(100 * time.Millisecond)
			app.Settle()
		}
	}
	shot := func(name string) {
		app.Settle()
		app.Screenshot("accept-settings/" + name)
	}
	section := func(id string) {
		fixture.ExpireToasts(app)
		fixture.SelectSettingsSection(app, id)
		app.WaitFor("id:settings-page-"+id, 3*time.Second)
	}

	// General.
	fixture.OpenSettingsSection(app, state.SettingsGeneral)
	shot("01-general")
	enter := fixture.ReadState(app, st.EnterToSend.GetUntracked)
	app.Press("id:settings-item-general.enter-to-send >> role:switch")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.EnterToSend.GetUntracked() != enter })
	app.WaitFor("id:settings-control >> text:All off", 3*time.Second)
	app.Press("id:settings-automation")
	app.Press("id:settings-control")
	for _, sw := range []struct {
		id  string
		get func(protocol.DaemonConfig) bool
	}{
		{"settings-terminal-hooks-switch", func(c protocol.DaemonConfig) bool { return c.EnableTerminalAgentHooks }},
		{"settings-browser-tools-switch", func(c protocol.DaemonConfig) bool { return c.BrowserTools }},
		{"settings-failed-checks-switch", func(c protocol.DaemonConfig) bool { return c.SendFailedChecks }},
		{"settings-usage-limit-auto-resume-switch", func(c protocol.DaemonConfig) bool { return c.UsageLimitAutoResume }},
		{"settings-review-auto-send-switch", func(c protocol.DaemonConfig) bool { return c.Review.AutoSend }},
	} {
		before := sw.get(cfg())
		app.Press("id:" + sw.id)
		waitCfg(sw.id, func(c protocol.DaemonConfig) bool { return sw.get(c) != before })
	}
	app.Press("id:settings-control")
	app.WaitForGone("id:settings-browser-tools-switch", 3*time.Second)
	app.WaitFor("id:settings-control >> text:1 enabled", 3*time.Second)
	app.Press("id:settings-language-select")
	app.Press("id:settings-language-select-3")
	app.WaitFor("id:settings-nav-general >> text:一般", 3*time.Second)
	// The General page stays mounted while its language changes: its pickers follow the new language too.
	app.WaitFor("id:settings-control >> text:1 件有効", 3*time.Second)
	app.WaitFor("id:settings-update-mode >> text:通知のみ", 3*time.Second)
	app.WaitFor("id:settings-update-channel >> text:安定版", 3*time.Second)
	shot("02-general-japanese")
	app.Press("id:settings-language-select")
	app.Press("id:settings-language-select-1")
	app.WaitFor("id:settings-nav-general >> text:General", 3*time.Second)

	// Appearance.
	section(state.SettingsAppearance)
	app.Press("id:settings-theme-select")
	app.Press("id:settings-theme-select-2")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.AppearancePref.GetUntracked() == "dark" })
	shot("03-appearance-dark")
	app.Press("id:settings-theme-select")
	app.Press("id:settings-theme-select-1")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.AppearancePref.GetUntracked() == "light" })
	tabs := fixture.ReadState(app, st.ShowWorkspaceTabs.GetUntracked)
	app.Press("id:settings-show-workspace-tabs")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.ShowWorkspaceTabs.GetUntracked() != tabs })
	app.ScrollIntoView("id:settings-chat-display-select")
	app.Press("id:settings-chat-display-select")
	app.Press("id:settings-chat-display-select-2")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.Chat.Display.GetUntracked() != "" && st.Chat.Display.GetUntracked() != "full" })
	outline := fixture.ReadState(app, st.Chat.OutlineEnabled.GetUntracked)
	app.Press("id:settings-chat-outline-switch")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.Chat.OutlineEnabled.GetUntracked() != outline })
	shot("04-appearance-chat")

	// Notifications.
	section(state.SettingsNotifications)
	shot("05-notifications")
	if !fixture.ReadState(app, st.NotificationPreferences).Enabled {
		t.Fatal("notifications start paused")
	}
	app.Press("id:settings-notify-enabled")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return !st.NotificationPreferences().Enabled })
	if app.Enabled("id:settings-notify-session-finished") || app.Enabled("id:settings-notify-test") {
		t.Fatal("event switches and the test button stay enabled while notifications are paused")
	}
	shot("06-notifications-paused")
	app.Press("id:settings-notify-enabled")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.NotificationPreferences().Enabled })
	finished := fixture.ReadState(app, st.NotificationPreferences).Events.SessionFinished
	app.Press("id:settings-notify-session-finished")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.NotificationPreferences().Events.SessionFinished != finished })
	app.Press("id:settings-notify-sound-picker")
	app.Press("id:settings-notify-sound-picker-1")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.NotificationPreferences().Sound == protocol.NotificationSoundChime })
	app.WaitFor("id:settings-notify-sound-preview", 3*time.Second)
	app.Press("id:settings-notify-test")
	app.WaitFor("id:settings-item-notifications.test >> text:/Sent|Not shown/", 5*time.Second)
	shot("07-notifications-chime")

	// Shortcuts: record, conflict, unassign, reset, reset all.
	section(state.SettingsShortcuts)
	first := state.ShortcutActions[0].ID
	app.Press("id:shortcut-record-" + first)
	app.WaitFor("id:shortcut-key-"+first+" >> text:Press keys", 3*time.Second)
	shot("08-shortcuts-recording")
	app.Key("mod+shift+9")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.Shell.ShortcutCombo(first) == "mod+shift+9" })
	if !app.Enabled("id:shortcut-reset-"+first) || !app.Enabled("id:shortcuts-reset-all") {
		t.Fatal("an overridden shortcut cannot be reset")
	}
	app.Press("id:shortcut-unassign-" + first)
	app.WaitFor("id:shortcut-key-"+first+" >> text:Unassigned", 3*time.Second)
	app.Press("id:shortcuts-reset-all")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return len(st.Shell.ShortcutOverrides.GetUntracked()) == 0 })
	shot("09-shortcuts")

	// Voice.
	section(state.SettingsVoice)
	app.ScrollIntoView("id:settings-voice-language")
	app.Type("id:settings-voice-language", "ja")
	app.Press("id:settings-page-voice >> text:Save")
	waitCfg("speech language", func(c protocol.DaemonConfig) bool { return c.Speech.Language == "ja" })
	// The toast says what happened, not the button's verb.
	app.WaitFor("text:Voice settings saved", 3*time.Second)
	shot("10-voice")

	// Providers: details, binary override, custom ACP validation and the ACP catalog.
	section(state.SettingsProviders)
	app.WaitFor("id:provider-row-demo", 5*time.Second)
	// Binary paths under the home directory show as ~/..., keeping the account name off the screen as the Daemon page does.
	if found := app.Query("id:settings-page-providers >> text:" + home + string(os.PathSeparator)); len(found) > 0 {
		t.Fatalf("a provider row shows the home directory: %d views", len(found))
	}
	shot("11-providers")
	app.Press("id:provider-detail-demo")
	app.WaitFor("id:provider-detail-dialog", 3*time.Second)
	shot("12-provider-detail")
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:provider-config-demo")
	app.WaitFor("id:provider-binary-input", 3*time.Second)
	shot("13-provider-binary")
	app.Press("id:provider-binary-save")
	app.WaitForGone("id:provider-binary-input", 3*time.Second)
	app.WaitFor("text:Saved the binary path of demo", 3*time.Second)
	app.Press("id:acp-catalog-open")
	app.WaitFor("id:acp-catalog-dialog", 3*time.Second)
	shot("14-acp-catalog")
	app.Press("id:acp-catalog-close")
	app.WaitForGone("id:acp-catalog-dialog", 3*time.Second)

	// Models & permissions: limits, auto-compact and metadata generation reach the daemon.
	section(state.SettingsModels)
	shot("15-models")
	app.ScrollIntoView("id:settings-limits-turn-cost")
	app.Press("id:settings-limits-turn-cost")
	app.Press("id:settings-limits-turn-cost-3")
	waitCfg("turn cost", func(c protocol.DaemonConfig) bool { return c.TurnMaxCostUSD == 5 })
	app.ScrollIntoView("id:settings-auto-compact-switch")
	compact := cfg().AutoCompact.Enabled
	app.Press("id:settings-auto-compact-switch")
	waitCfg("auto-compact", func(c protocol.DaemonConfig) bool { return c.AutoCompact.Enabled != compact })
	if !cfg().AutoCompact.Enabled {
		app.Press("id:settings-auto-compact-switch")
		waitCfg("auto-compact on", func(c protocol.DaemonConfig) bool { return c.AutoCompact.Enabled })
	}
	app.WaitUntil(3*time.Second, func() bool { return app.Enabled("id:settings-auto-compact-threshold") })
	app.Press("id:settings-auto-compact-threshold")
	app.Press("id:settings-auto-compact-threshold-0")
	waitCfg("auto-compact threshold", func(c protocol.DaemonConfig) bool { return c.AutoCompact.ThresholdPercent == 50 })
	app.Type("id:settings-auto-compact-instructions", "Keep file paths")
	app.Submit("id:settings-auto-compact-instructions")
	waitCfg("auto-compact instructions", func(c protocol.DaemonConfig) bool { return c.AutoCompact.Instructions == "Keep file paths" })
	app.ScrollIntoView("id:settings-metadata-instructions")
	if app.Enabled("id:settings-metadata-instructions-save") {
		t.Fatal("metadata Save is enabled with nothing changed")
	}
	app.Type("id:settings-metadata-instructions", "Short titles")
	fixture.ExpireToasts(app)
	app.Press("id:settings-metadata-instructions-save")
	waitCfg("metadata instructions", func(c protocol.DaemonConfig) bool { return c.MetadataGeneration.Instructions == "Short titles" })
	app.Press("id:settings-metadata-mode")
	app.Press("id:settings-metadata-mode-1")
	app.WaitFor("id:settings-metadata-model", 3*time.Second)
	shot("16-models-metadata")

	// Profiles: the name is required, a saved profile lists and deletes.
	section(state.SettingsProfiles)
	shot("17-profiles")
	app.ScrollIntoView("id:profile-save")
	app.Press("id:profile-save")
	app.WaitFor("id:profile-form-error", 3*time.Second)
	shot("18-profile-error")
	app.Type("id:profile-name-input", "Reviewer")
	app.Type("id:profile-mcp-input", "{not json")
	app.Press("id:profile-save")
	app.WaitFor("id:profile-form-error >> text:/MCP/", 3*time.Second)
	app.Clear("id:profile-mcp-input")
	app.Press("id:profile-save")
	app.WaitForGone("id:profile-form-error", 3*time.Second)
	var profileID string
	fixture.WaitState(t, app, 5*time.Second, func() bool {
		for _, p := range st.Profiles.GetUntracked() {
			if p.Name == "Reviewer" {
				profileID = p.ID
				return true
			}
		}
		return false
	})
	app.WaitFor("id:profile-edit-"+profileID, 3*time.Second)
	app.Press("id:profile-edit-" + profileID)
	app.WaitFor("id:profile-cancel-edit", 3*time.Second)
	shot("19-profile-edit")
	app.Press("id:profile-cancel-edit")
	app.WaitForGone("id:profile-cancel-edit", 3*time.Second)
	app.Press("id:settings-page-profiles >> label:Delete")
	app.WaitForGone("id:profile-edit-"+profileID, 5*time.Second)

	// Prompts: a new prompt saves, lists and deletes.
	section(state.SettingsPrompts)
	shot("20-prompts")
	app.Press("id:settings-prompt-new")
	app.WaitFor("id:prompt-editor-dialog", 3*time.Second)
	app.Type("id:prompt-editor-name", "accept-check")
	app.Type("id:prompt-editor-body", "Check the build")
	shot("21-prompt-editor")
	app.Press("id:prompt-editor-save")
	app.WaitForGone("id:prompt-editor-dialog", 5*time.Second)
	app.WaitFor("id:settings-prompt-accept-check", 5*time.Second)
	app.Press("id:settings-prompt-delete-accept-check")
	app.WaitFor("id:prompt-delete-dialog", 3*time.Second)
	app.Press("id:prompt-delete-confirm")
	app.WaitForGone("id:settings-prompt-accept-check", 5*time.Second)

	// Session tools: groups follow the master switch.
	section(state.SettingsSessionTools)
	shot("22-session-tools")
	app.Press("id:settings-tool-group-" + protocol.KajiToolGroupVisuals)
	waitCfg("tool group off", func(c protocol.DaemonConfig) bool {
		return slices.Contains(c.DisabledKajiToolGroups, protocol.KajiToolGroupVisuals)
	})
	tools := cfg().InjectKajiTools
	app.Press("id:settings-kaji-tools-switch")
	waitCfg("kaji tools", func(c protocol.DaemonConfig) bool { return c.InjectKajiTools != tools })
	if tools {
		app.WaitUntil(3*time.Second, func() bool { return !app.Enabled("id:settings-tool-group-" + protocol.KajiToolGroupWorkspace) })
	}
	shot("23-session-tools-off")
	app.Press("id:settings-kaji-tools-switch")
	waitCfg("kaji tools back", func(c protocol.DaemonConfig) bool { return c.InjectKajiTools == tools })

	// Worktree cleanup.
	section(state.SettingsWorktrees)
	trees := filepath.Join(t.TempDir(), "worktrees")
	app.Type("id:settings-worktree-folder", trees)
	app.Submit("id:settings-worktree-folder")
	waitCfg("worktree folder", func(c protocol.DaemonConfig) bool { return c.Worktrees.Root == trees })
	// A folder the daemon cannot use is refused with the reason, and the saved one comes back.
	app.Clear("id:settings-worktree-folder")
	app.Type("id:settings-worktree-folder", "worktrees")
	app.Submit("id:settings-worktree-folder")
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:settings-worktree-folder").Text == trees })
	shot("24-worktree-folder")
	app.Clear("id:settings-worktree-folder")
	app.Submit("id:settings-worktree-folder")
	waitCfg("worktrees beside the repository", func(c protocol.DaemonConfig) bool { return c.Worktrees.Root == "" })
	merged := cfg().WorkspaceCleanupRules().Merged
	app.Press("id:settings-cleanup-merged")
	waitCfg("cleanup merged", func(c protocol.DaemonConfig) bool { return c.WorkspaceCleanupRules().Merged != merged })
	app.Press("id:settings-cleanup-inactive-days")
	app.Press("id:settings-cleanup-inactive-days-3")
	waitCfg("cleanup days", func(c protocol.DaemonConfig) bool { return c.WorkspaceCleanupRules().Inactive.Days == 30 })
	app.WaitFor("id:settings-cleanup-inactive-action", 3*time.Second)
	shot("24-cleanup")

	// Integrations.
	section(state.SettingsIntegrations)
	shot("25-integrations")

	// Secrets: validation hints, add, replace, delete.
	section(state.SettingsSecrets)
	app.WaitFor("id:settings-secrets-empty", 5*time.Second)
	shot("26-secrets-empty")
	app.Press("id:settings-secrets-add")
	app.WaitFor("id:settings-secrets-form", 3*time.Second)
	app.Type("id:settings-secrets-name", "bad name")
	app.WaitFor("id:settings-secrets-form >> text:/letters/", 3*time.Second)
	if app.Enabled("id:settings-secrets-save") {
		t.Fatal("Save is enabled for an invalid secret name")
	}
	app.Clear("id:settings-secrets-name")
	app.Type("id:settings-secrets-name", "ACCEPT_TOKEN")
	app.Type("id:settings-secrets-value", "ab")
	shot("27-secrets-validation")
	if app.Enabled("id:settings-secrets-save") {
		t.Fatal("Save is enabled for a too-short value")
	}
	app.Type("id:settings-secrets-value", "cdefghijklmnopqrstuvwxyz")
	app.Press("id:settings-secrets-save")
	app.WaitFor("id:settings-secrets-row-ACCEPT_TOKEN", 5*time.Second)
	shot("28-secrets-row")
	app.Press("id:settings-secrets-replace-ACCEPT_TOKEN")
	app.WaitFor("id:settings-secrets-form", 3*time.Second)
	if app.Enabled("id:settings-secrets-name") {
		t.Fatal("the name is editable while replacing")
	}
	app.Press("id:settings-secrets-cancel")
	app.WaitForGone("id:settings-secrets-form", 3*time.Second)
	app.Press("id:settings-secrets-delete-ACCEPT_TOKEN")
	app.WaitFor("id:settings-secrets-empty", 5*time.Second)

	// Connections.
	section(state.SettingsHosts)
	shot("29-hosts")
	section(state.SettingsDevices)
	app.WaitFor("id:settings-page-devices >> text:This device", 5*time.Second)
	other := fixture.DialTestDaemon(t, d)
	app.WaitUntil(5*time.Second, func() bool { return len(app.Query("id:settings-page-devices >> text:Disconnect")) >= 2 })
	shot("30-devices")
	_ = other
	section(state.SettingsAccess)
	app.WaitFor("id:access-clients", 5*time.Second)
	shot("31-access")
	section(state.SettingsTunnels)
	shot("32-tunnels")
	// Registering a push device lists it and toasts what happened, not the button's verb.
	app.ScrollIntoView("id:settings-item-push.register-device")
	app.Type("id:settings-item-push.register-device >> role:textbox", "accept-push-token")
	fixture.ExpireToasts(app)
	app.Press("id:settings-page-tunnels >> text:Save")
	fixture.WaitState(t, app, 5*time.Second, func() bool {
		return slices.ContainsFunc(st.PushDevices.GetUntracked(), func(d protocol.PushDevice) bool { return d.Token == "accept-push-token" })
	})
	app.WaitFor("text:Push device registered", 3*time.Second)

	// Daemon: resource warnings, the update restart cap, logs.
	section(state.SettingsDaemon)
	app.WaitFor("id:settings-daemon-status", 5*time.Second)
	shot("33-daemon")
	pressure := cfg().HostPressureWarnings
	app.Press("id:settings-host-pressure")
	waitCfg("host pressure", func(c protocol.DaemonConfig) bool { return c.HostPressureWarnings != pressure })
	if app.Exists("id:settings-daemon-update-restarts") {
		app.Press("id:settings-daemon-update-restarts")
		app.Press("id:settings-daemon-update-restarts-4")
		waitCfg("update restarts", func(c protocol.DaemonConfig) bool { return c.UpdateRestartWindow.EffectiveMaxPerDay() == 6 })
	}
	// The password of the proxy goes to the host and does not come back.
	app.ScrollIntoView("id:settings-proxy")
	app.Type("id:settings-proxy", "http://me:let-me-out-9@127.0.0.1:7890")
	app.Submit("id:settings-proxy")
	waitCfg("proxy", func(c protocol.DaemonConfig) bool {
		return c.Proxy.URL == "http://me@127.0.0.1:7890" && c.Proxy.PasswordSet
	})
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:settings-proxy").Text == "http://me@127.0.0.1:7890" })
	app.Type("id:settings-proxy-bypass", "example.com")
	app.Submit("id:settings-proxy-bypass")
	waitCfg("hosts reached directly", func(c protocol.DaemonConfig) bool { return c.Proxy.Bypass == "example.com" })
	// A test of the proxy says what is wrong with it. This one turns everybody away.
	strict := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusProxyAuthRequired) }))
	t.Cleanup(strict.Close)
	app.Clear("id:settings-proxy")
	app.Type("id:settings-proxy", strict.URL)
	app.Submit("id:settings-proxy")
	waitCfg("another proxy", func(c protocol.DaemonConfig) bool { return c.Proxy.URL == strict.URL })
	app.Press("id:settings-proxy-test")
	app.WaitFor("text:Proxy Authentication Required", 10*time.Second)
	shot("33b-proxy")
	app.Clear("id:settings-proxy")
	app.Submit("id:settings-proxy")
	waitCfg("no proxy", func(c protocol.DaemonConfig) bool { return c.Proxy.URL == "" && !c.Proxy.PasswordSet })
	app.ScrollIntoView("id:settings-daemon-logs")
	app.Press("id:settings-daemon-logs")
	app.WaitFor("id:daemon-logs-dialog", 3*time.Second)
	shot("34-daemon-logs")
	app.Press("id:daemon-logs-close")
	app.WaitForGone("id:daemon-logs-dialog", 3*time.Second)

	// About.
	section(state.SettingsAbout)
	shot("35-about")
	app.Press("id:settings-whats-new")
	app.WaitFor("id:changelog-dialog", 3*time.Second)
	app.Press("id:changelog-close")
	app.WaitForGone("id:changelog-dialog", 3*time.Second)

	// Devices: disconnecting another session drops its row (last, as it may be the test's own client).
	section(state.SettingsDevices)
	app.Press("id:settings-page-devices >> text:Disconnect >> nth=0")
	app.WaitUntil(5*time.Second, func() bool { return len(app.Query("id:settings-page-devices >> text:Disconnect")) == 1 })

	// A narrow window beside the open sidebar: the section strip replaces the list, so a provider row keeps room for its title.
	app.Resize(700, 860)
	app.WaitFor("id:settings-section-strip", 3*time.Second)
	section(state.SettingsProviders)
	if w := app.Find("id:provider-row-demo >> text:Kaji Demo Agent").Frame.Size.Width; w < 80 {
		t.Fatalf("the demo provider's title is squeezed to %vpt", w)
	}
	shot("36-compact-providers")
	section(state.SettingsSecrets)
	shot("37-compact-secrets")
}
