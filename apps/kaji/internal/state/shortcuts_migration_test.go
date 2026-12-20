package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// keymapPlatforms are the desktop platforms whose key names (core.KeyLabel) decide whether two keys are the same press.
var keymapPlatforms = []struct {
	name  string
	os    core.OS
	apple bool
}{
	{"macos", core.OSMacOS, true},
	{"windows", core.OSWindows, false},
	{"linux", core.OSLinux, false},
}

// newKeymapShell is a shell state with the stores the keymap migration reads, over a copy of storage.
func newKeymapShell(storage map[string]string) *ShellUIState {
	backend := mapBackend{}
	for k, v := range storage {
		backend[k] = v
	}
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(backend), Post: func(func()) {}})
	return &ShellUIState{
		app:                 &AppState{Scope: cx},
		ShortcutOverrides:   core.NewPersisted(cx, "kaji.shortcutOverrides", map[string]string(nil), core.PersistOptions{}),
		OnboardingCompleted: core.NewPersisted(cx, "kaji.onboardingCompleted", false, core.PersistOptions{}),
		LastSeenRelease:     core.NewPersisted(cx, "kaji.lastSeenRelease", "", core.PersistOptions{}),
		KeymapNoticeSeen:    core.NewPersisted(cx, "kaji.keymapNoticeSeen", false, core.PersistOptions{}),
		OnboardingOpen:      core.NewSignal(cx, false),
		OnboardingStep:      core.NewSignal(cx, OnboardingAppearance),
		OnboardingSteps:     core.NewSignalFunc(cx, onboardingReplay, slices.Equal[[]int]),
		ChangelogOpen:       core.NewSignal(cx, false),
		KeymapNotice:        core.NewSignal(cx, false),
	}
}

// assertNoConflicts fails the test when any two actions' current keys are one press on any desktop platform where both work.
func assertNoConflicts(t *testing.T, sh *ShellUIState) {
	t.Helper()
	for _, p := range keymapPlatforms {
		for _, a := range ShortcutActions {
			combo := sh.ShortcutCombo(a.ID)
			if other := sh.shortcutConflictOn(a.ID, combo, p.os, p.apple); other != "" {
				t.Errorf("%s: %s and %s are both on %s (%s)", p.name, a.ID, other, combo, core.KeyLabel(combo, p.os, p.apple, ""))
			}
		}
	}
}

func TestChangedDefaultsAreTheDefaults(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range ChangedDefaults {
		a, ok := ShortcutActionByID(c.ActionID)
		if !ok {
			t.Fatalf("%s is not an action", c.ActionID)
		}
		if seen[c.ActionID] {
			t.Fatalf("%s is listed twice", c.ActionID)
		}
		seen[c.ActionID] = true
		if a.Default != c.New {
			t.Errorf("%s defaults to %q, the comparison says %q", c.ActionID, a.Default, c.New)
		}
		if c.Family == "" {
			t.Errorf("%s has no comparison row", c.ActionID)
		}
	}
	for n := 1; n <= JumpSlots; n++ {
		if !seen[WorkspaceJumpAction(n)] {
			t.Errorf("%s is missing from the comparison", WorkspaceJumpAction(n))
		}
	}
}

func TestDefaultKeysHaveNoConflictOnAnyPlatform(t *testing.T) {
	sh := newKeymapShell(nil)
	assertNoConflicts(t, sh)
	// mod+y is redo on Windows and Linux, so no default takes it on any platform.
	for _, p := range keymapPlatforms {
		redo := core.KeyLabel("mod+y", p.os, p.apple, "")
		for _, a := range ShortcutActions {
			if a.Default != "" && core.KeyLabel(a.Default, p.os, p.apple, "") == redo {
				t.Errorf("%s: %s defaults to %s", p.name, a.ID, redo)
			}
		}
	}
}

func TestKeepLegacyKeys(t *testing.T) {
	sh := newKeymapShell(nil)
	if sh.LegacyKeysKept() {
		t.Fatal("the default keys count as the legacy ones")
	}
	sh.KeepLegacyKeys()
	if got := sh.ShortcutCombo("pane.chat"); got != "mod+1" {
		t.Fatalf("pane.chat = %q after KeepLegacyKeys, want mod+1", got)
	}
	if got := sh.ShortcutCombo("pane.scripts"); got != "mod+7" {
		t.Fatalf("pane.scripts = %q after KeepLegacyKeys, want mod+7", got)
	}
	for n := 1; n <= JumpSlots; n++ {
		if got := sh.ShortcutCombo(WorkspaceJumpAction(n)); got != "" {
			t.Fatalf("%s = %q after KeepLegacyKeys, want unassigned", WorkspaceJumpAction(n), got)
		}
	}
	if got := sh.ShortcutCombo("nav.home"); got != "mod+8" {
		t.Fatalf("nav.home = %q after KeepLegacyKeys, want mod+8", got)
	}
	if !sh.LegacyKeysKept() {
		t.Fatal("LegacyKeysKept is false after KeepLegacyKeys")
	}
	assertNoConflicts(t, sh)

	// Turning it off gives the defaults back and leaves the user's other rebinds alone.
	sh.SetShortcut("theme.cycle", "mod+alt+j")
	sh.UseNewKeys()
	if got := sh.ShortcutCombo("pane.chat"); got != "mod+alt+1" {
		t.Fatalf("pane.chat = %q after UseNewKeys, want mod+alt+1", got)
	}
	if got := sh.ShortcutCombo(WorkspaceJumpAction(1)); got != "mod+1" {
		t.Fatalf("workspace.jump.1 = %q after UseNewKeys, want mod+1", got)
	}
	if got := sh.ShortcutOverrides.GetUntracked(); len(got) != 1 || got["theme.cycle"] != "mod+alt+j" {
		t.Fatalf("overrides after UseNewKeys = %v, want only theme.cycle", got)
	}
	if sh.LegacyKeysKept() {
		t.Fatal("LegacyKeysKept is true after UseNewKeys")
	}
}

func TestShortcutConflictNamesKeysByPlatform(t *testing.T) {
	sh := newKeymapShell(nil)
	// Outside Apple platforms mod is Control, so ctrl+k is the command center's mod+k there and a key of its own on macOS.
	if got := sh.shortcutConflictOn("search.chats", "ctrl+k", core.OSWindows, false); got != "command-center.toggle" {
		t.Fatalf("ctrl+k on Windows conflicts with %q, want command-center.toggle", got)
	}
	if got := sh.shortcutConflictOn("search.chats", "ctrl+k", core.OSMacOS, true); got != "" {
		t.Fatalf("ctrl+k on macOS conflicts with %q, want none", got)
	}
	// The modifiers' order does not make another key.
	if got := sh.shortcutConflictOn("search.chats", "shift+mod+u", core.OSLinux, false); got != "workspace.navigate.next_attention" {
		t.Fatalf("shift+mod+u conflicts with %q, want workspace.navigate.next_attention", got)
	}
}

func TestKeymapNoticeDue(t *testing.T) {
	cases := []struct {
		name    string
		storage map[string]string
		want    bool
	}{
		{"new user", nil, false},
		{"after onboarding on an older version", map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`}, true},
		{"after the release notes of an older version", map[string]string{"kaji.lastSeenRelease": `{"version":0,"value":"0.1.0"}`}, true},
		{"already shown", map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`, "kaji.keymapNoticeSeen": `{"version":0,"value":true}`}, false},
		{"rebound a pane", map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`, "kaji.shortcutOverrides": `{"version":0,"value":{"pane.chat":"mod+shift+1"}}`}, false},
		{"rebound Bots", map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`, "kaji.shortcutOverrides": `{"version":0,"value":{"nav.home":"mod+alt+8"}}`}, false},
		{"rebound an unchanged action", map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`, "kaji.shortcutOverrides": `{"version":0,"value":{"theme.cycle":"mod+alt+j"}}`}, true},
	}
	for _, c := range cases {
		if got := newKeymapShell(c.storage).KeymapNoticeDue(); got != c.want {
			t.Errorf("%s: KeymapNoticeDue = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWhatsNewShowsTheKeymapOnce(t *testing.T) {
	sh := newKeymapShell(map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`, "kaji.lastSeenRelease": `{"version":0,"value":"0.1.0"}`})
	// No newer release, but the keys changed: the sheet opens on the comparison.
	sh.OpenWhatsNew(false, true)
	if !sh.ChangelogOpen.GetUntracked() || !sh.KeymapNotice.GetUntracked() {
		t.Fatal("What's New did not open on the key comparison")
	}
	// Turning the switch on rebinds the changed actions; the comparison stays until the sheet closes.
	sh.KeepLegacyKeys()
	if !sh.KeymapNotice.GetUntracked() {
		t.Fatal("the comparison left the open sheet once its switch rebound the keys")
	}
	sh.CloseChangelog("0.1.0")
	if sh.KeymapNotice.GetUntracked() || !sh.KeymapNoticeSeen.GetUntracked() {
		t.Fatal("closing the sheet did not mark the comparison seen")
	}
	sh.UseNewKeys()
	sh.OpenWhatsNew(false, true)
	if sh.ChangelogOpen.GetUntracked() {
		t.Fatal("What's New opened again with nothing new")
	}
	// A newer release opens the sheet without the comparison seen before.
	sh.OpenWhatsNew(true, true)
	if !sh.ChangelogOpen.GetUntracked() || sh.KeymapNotice.GetUntracked() {
		t.Fatal("a newer release did not open the sheet alone")
	}

	// A user who starts on the new keys never sees the comparison.
	fresh := newKeymapShell(nil)
	fresh.CompleteOnboarding("0.1.0")
	if fresh.KeymapNoticeDue() {
		t.Fatal("the comparison is due after onboarding on the new keys")
	}
}

func TestWhatsNewLeavesTheKeymapToAKeyboard(t *testing.T) {
	sh := newKeymapShell(map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`, "kaji.lastSeenRelease": `{"version":0,"value":"0.1.0"}`})
	// On a phone the changed keys alone open nothing, however often the app starts.
	for i := 0; i < 2; i++ {
		sh.OpenWhatsNew(false, false)
		if sh.ChangelogOpen.GetUntracked() {
			t.Fatal("What's New opened on a phone for the keys alone")
		}
	}
	// A newer release opens the sheet without the comparison, and closing it leaves the comparison unseen.
	sh.OpenWhatsNew(true, false)
	if !sh.ChangelogOpen.GetUntracked() || sh.KeymapNotice.GetUntracked() {
		t.Fatal("a phone's What's New did not show the release alone")
	}
	sh.CloseChangelog("0.2.0")
	if sh.KeymapNoticeSeen.GetUntracked() {
		t.Fatal("a phone marked the comparison it never showed as seen")
	}
	// A desktop on the same storage still compares the keys, once.
	sh.OpenWhatsNew(false, true)
	if !sh.ChangelogOpen.GetUntracked() || !sh.KeymapNotice.GetUntracked() {
		t.Fatal("a desktop after the phone did not open on the key comparison")
	}
	sh.CloseChangelog("0.2.0")
	sh.OpenWhatsNew(false, true)
	if sh.ChangelogOpen.GetUntracked() {
		t.Fatal("the comparison opened again on the desktop after it was shown")
	}
}
