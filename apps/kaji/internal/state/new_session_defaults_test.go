package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNewSessionProvider(t *testing.T) {
	ready := func(id string) protocol.ProviderSnapshotEntry {
		return protocol.ProviderSnapshotEntry{Provider: id, Status: protocol.ProviderStatusReady, Enabled: true}
	}
	missing := func(id string) protocol.ProviderSnapshotEntry {
		return protocol.ProviderSnapshotEntry{Provider: id, Status: protocol.ProviderStatusUnavailable, Enabled: true}
	}
	disabled := func(id string) protocol.ProviderSnapshotEntry {
		p := ready(id)
		p.Enabled = false
		return p
	}
	prefer := func(id string) ComposerPreferences { return ComposerPreferences{Provider: id} }
	tests := []struct {
		name      string
		prefs     ComposerPreferences
		providers []protocol.ProviderSnapshotEntry
		want      string
	}{
		{"preference ready", prefer("codex"), []protocol.ProviderSnapshotEntry{ready("claude"), ready("codex"), ready("demo")}, "codex"},
		{"preference for the demo", prefer("demo"), []protocol.ProviderSnapshotEntry{ready("claude"), ready("demo")}, "demo"},
		{"preference before providers are listed", prefer("codex"), nil, "codex"},
		{"no preference, claude ready", ComposerPreferences{}, []protocol.ProviderSnapshotEntry{ready("claude"), ready("codex"), ready("demo")}, "claude"},
		{"no preference, demo listed first", ComposerPreferences{}, []protocol.ProviderSnapshotEntry{ready("demo"), missing("claude"), ready("codex")}, "codex"},
		{"preference no longer installed", prefer("codex"), []protocol.ProviderSnapshotEntry{ready("claude"), missing("codex"), ready("demo")}, "claude"},
		{"preference disabled", prefer("codex"), []protocol.ProviderSnapshotEntry{disabled("codex"), disabled("claude"), ready("demo")}, "demo"},
		{"only the demo", ComposerPreferences{}, []protocol.ProviderSnapshotEntry{missing("claude"), missing("codex"), ready("demo")}, "demo"},
		{"nothing listed", ComposerPreferences{}, nil, "demo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewSessionProvider(tt.prefs, tt.providers); got != tt.want {
				t.Fatalf("NewSessionProvider = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewSessionConfigUsesProviderPreference(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Chat.remember("codex", "gpt-6-luna", "full-access", "high")
	s.Chat.remember("claude", "claude-opus-5-5", "plan", "")
	if got := s.DefaultNewSessionProvider(); got != "claude" {
		t.Fatalf("default provider %q, want the last used claude", got)
	}
	want := protocol.SessionConfig{Provider: "codex", Model: "gpt-6-luna", Mode: "full-access", ThinkingOption: "high"}
	if got := s.NewSessionConfig("codex"); got.Provider != want.Provider || got.Model != want.Model || got.Mode != want.Mode || got.ThinkingOption != want.ThinkingOption {
		t.Fatalf("codex config %+v, want %+v", got, want)
	}
	if got := s.NewSessionConfig("gemini"); got.Provider != "gemini" || got.Model != "" || got.Mode != "" || got.ThinkingOption != "" {
		t.Fatalf("a provider never used takes its own defaults, got %+v", got)
	}
}

func TestOnboardingAgentPreferences(t *testing.T) {
	backend := mapBackend{}
	s := newComposerTestState(backend)
	s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Enabled: true, Status: protocol.ProviderStatusReady}})
	h := &HomeState{app: s, Config: core.NewSignalFunc(s.Scope, protocol.SessionConfig{}, nil)}
	s.Chat.remember("codex", "old", "plan", "high")
	h.SetDefaultProvider("codex")
	for _, model := range []string{"new", "", "old"} {
		h.SetDefaultModel(model)
		got := s.NewSessionConfig("codex")
		if got.Model != model || got.Mode != "plan" || got.ThinkingOption != h.Config.Get().ThinkingOption || (model == "old") != (got.ThinkingOption == "high") {
			t.Fatalf("new task has %+v after choosing model %q", got, model)
		}
	}
	if got := newComposerTestState(backend).NewSessionConfig("codex"); got.Model != "" || got.Mode != "" {
		t.Fatal("a host preference leaked to device storage")
	}
	s.opts.DaemonURL = "wss://session.example/ws"
	if s.LocalProviderHost() {
		t.Fatal("a remote daemon in the local slot would run a sign-in command on this device")
	}
	s.opts.DaemonURL = "ws://127.0.0.1:6767/ws"
	if !s.LocalProviderHost() {
		t.Fatal("a local daemon should support sign-in")
	}
	s.ActiveHostID.Set("remote")
	if s.LocalProviderHost() {
		t.Fatal("a paired host would run a sign-in command on this device")
	}
}

func TestProjectWorktreePreference(t *testing.T) {
	backend := mapBackend{}
	s := newComposerTestState(backend)
	s.Projects = core.NewSignalFunc(s.Scope, []protocol.Project{{ID: "p-shop", Path: "/src/shop", IsGitRepo: true}, {ID: "p-blog", Path: "/src/blog", IsGitRepo: true}, {ID: "p-notes", Path: "/src/notes"}}, nil)

	if s.ProjectWorktreePreference("/src/shop") {
		t.Fatal("a project with no workspace created yet starts with a worktree")
	}
	s.RememberProjectWorktree("/src/shop/", true)
	if !s.ProjectWorktreePreference("/src/shop") {
		t.Fatal("the shop project did not remember its worktree")
	}
	// Every folder of the project shares its last choice, and other projects keep their own.
	if !s.ProjectWorktreePreference("/src/shop/api") {
		t.Fatal("a folder inside the shop project did not take the project's choice")
	}
	if s.ProjectWorktreePreference("/src/blog") || s.ProjectWorktreePreference("/src/shopping") {
		t.Fatal("another project took the shop project's choice")
	}
	s.RememberProjectWorktree("/src/notes", true)
	if s.ProjectWorktreePreference("/src/notes") {
		t.Fatal("a project outside Git starts with a worktree")
	}
	s.RememberProjectWorktree("/src/shop/api", false)
	if s.ProjectWorktreePreference("/src/shop") {
		t.Fatal("the shop project kept a choice a later workspace in it changed")
	}
	s.RememberProjectWorktree("/src/shop", true)

	// A device reload gets the snapshot from the daemon, including choices for folders without a project.
	s.RememberProjectWorktree("/tmp/scratch", true)
	s.Chat.remember("codex", "gpt-6.3-astra", "", "")
	relaunched := newComposerTestState(backend)
	relaunched.Projects = core.NewSignalFunc(relaunched.Scope, []protocol.Project(nil), nil)
	if relaunched.ProjectWorktreePreference("/tmp/scratch") {
		t.Fatal("worktree leaked to device storage")
	}
	relaunched.Chat.receivePreferences(nil, s.Chat.Preferences.GetUntracked())
	if !relaunched.ProjectWorktreePreference("/tmp/scratch") {
		t.Fatal("the worktree choice was lost")
	}
	if !relaunched.ProjectWorktreePreference("/src/shop") {
		t.Fatal("the shop project's last choice was lost")
	}
	if got := relaunched.Chat.Preferences.GetUntracked().Provider; got != "codex" {
		t.Fatalf("remembering a worktree dropped the provider preference, got %q", got)
	}

	// Another host's project at the same path keeps its own choice.
	relaunched.ActiveHostID.Set("remote")
	relaunched.Chat.resetPreferences()
	if relaunched.ProjectWorktreePreference("/tmp/scratch") {
		t.Fatal("a project on another host took this host's choice")
	}
}
