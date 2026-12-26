package state

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func TestSettingsHighlightWaitsForLayout(t *testing.T) {
	s := newMobileTestState(t)
	s.SettingsSection = core.NewSignal(s.Scope, "")
	s.SettingsHighlight = core.NewSignal(s.Scope, "")
	s.OpenSetting("tunnels.cloudflared")
	s.OpenSetting("tunnels.tailscale")
	s.SettingVisible("tunnels.cloudflared")
	if s.stopSettingHighlight != nil || s.SettingsHighlight.GetUntracked() != "tunnels.tailscale" {
		t.Fatal("a stale layout started the pending highlight timer")
	}
	s.SettingVisible("tunnels.tailscale")
	if s.stopSettingHighlight == nil {
		t.Fatal("the visible row did not start its highlight timer")
	}
	s.OpenSetting("general")
	if s.stopSettingHighlight != nil || s.SettingsHighlight.GetUntracked() != "" {
		t.Fatal("leaving a section retained its highlight")
	}
}

func TestSettingsSectionsGrouped(t *testing.T) {
	seen := map[string]bool{}
	groups := map[SettingsGroup]bool{}
	last := SettingsGroup("start")
	for _, s := range SettingsSections {
		if seen[s.ID] {
			t.Errorf("section %q is listed twice", s.ID)
		}
		seen[s.ID] = true
		// A group's sections are listed together, and those of no group come last.
		if s.Group != last {
			if groups[s.Group] {
				t.Errorf("group %q is split: section %q comes after another group", s.Group, s.ID)
			}
			if last == "" {
				t.Errorf("section %q of group %q comes after the sections of no group", s.ID, s.Group)
			}
			groups[s.Group] = true
			last = s.Group
		}
	}
	for _, g := range []SettingsGroup{SettingsGroupGeneral, SettingsGroupSessions, SettingsGroupCode, SettingsGroupConnections} {
		if !groups[g] {
			t.Errorf("group %q has no section", g)
		}
	}
}

func TestLegacySettingsSectionsResolve(t *testing.T) {
	// The section ids of the flat list before the groups, which callers and links still pass.
	for _, id := range []string{"general", "appearance", "notifications", "hosts", "access", "secrets", "providers", "profiles", "prompts", "voice", "tunnels", "integrations", "shortcuts"} {
		section, setting := ResolveSetting(id)
		if section != id || setting != "" {
			t.Errorf("ResolveSetting(%q) = %q, %q; want the section itself", id, section, setting)
		}
		if !IsSettingsSection(section) {
			t.Errorf("old section %q resolves to %q, which is not a section", id, section)
		}
	}
	if section, setting := ResolveSetting("gone"); section != SettingsGeneral || setting != "" {
		t.Errorf("ResolveSetting(an unknown id) = %q, %q; want General", section, setting)
	}
}

func TestSettingsIndex(t *testing.T) {
	en := locales.In("en")
	seen := map[string]bool{}
	for _, e := range SettingsIndex {
		if seen[e.ID] {
			t.Errorf("setting %q is indexed twice", e.ID)
		}
		seen[e.ID] = true
		if IsSettingsSection(e.ID) {
			t.Errorf("setting %q has a section's id", e.ID)
		}
		if !IsSettingsSection(e.Section) {
			t.Errorf("setting %q is in %q, which is not a section", e.ID, e.Section)
		}
		if strings.TrimSpace(e.Title(en)) == "" {
			t.Errorf("setting %q has no title", e.ID)
		}
		if section, setting := ResolveSetting(e.ID); section != e.Section || setting != e.ID {
			t.Errorf("ResolveSetting(%q) = %q, %q; want %q and the setting", e.ID, section, setting, e.Section)
		}
	}
	// A setting is found by the name its row shows, in every language.
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		msgs := locales.In(lang)
		for id, want := range map[string]string{
			"daemon.server-id":    msgs.DaemonServerId(),
			"daemon.version":      msgs.DaemonVersionLabel(),
			"daemon.host-machine": msgs.DaemonHostMachine(),
			"voice.stt-endpoint":  msgs.VoiceSTTEndpoint(),
			"voice.tts-endpoint":  msgs.VoiceTTSEndpoint(),
		} {
			if e, _ := SettingByID(id); e.Title(msgs) != want {
				t.Errorf("setting %q is called %q in %s, where its row says %q", id, e.Title(msgs), lang, want)
			}
		}
	}
	// Settings that left their old section resolve to the one they live in now.
	for id, want := range map[string]string{
		"hosts.target-local":    SettingsHosts,
		"tunnels.target-build":  SettingsTunnels,
		"auto-review.model":     SettingsModels,
		"limits.turn-time":      SettingsModels,
		"auto-compact.enabled":  SettingsModels,
		"metadata.selection":    SettingsModels,
		"session-tools.enabled": SettingsSessionTools,
		"cleanup.merged":        SettingsWorktrees,
		"daemon.keep-awake":     SettingsDaemon,
		"daemon.quit-guard":     SettingsDaemon,
		"daemon.cli":            SettingsDaemon,
		"plugins.enabled":       SettingsPlugins,
		// Tunnels & Hub and Integrations, which search used to find nothing in.
		"tunnels.cloudflared":        SettingsTunnels,
		"tunnels.tailscale":          SettingsTunnels,
		"hub.add-host":               SettingsTunnels,
		"hub.directory-sync":         SettingsTunnels,
		"push.register-device":       SettingsTunnels,
		"integrations.github-issues": SettingsIntegrations,
		"integrations.linear":        SettingsIntegrations,
		"integrations.jira":          SettingsIntegrations,
		"integrations.cloudflare":    SettingsIntegrations,
	} {
		if section, _ := ResolveSetting(id); section != want {
			t.Errorf("ResolveSetting(%q) = %q, want %q", id, section, want)
		}
	}
}
