//go:build !js

package providers

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNewAccountNames(t *testing.T) {
	for _, tc := range []struct{ kind, name, taken, id, label string }{
		{"claude", "Work", "", "claude-work", "Claude Code · Work"},
		{"codex", "Côté client #2", "", "codex-c-t-client-2", "Codex · Côté client #2"},
		{"claude", "仕事", "", "claude-account", "Claude Code · 仕事"},
		{"claude", "work", "claude-work", "claude-work-2", "Claude Code · work"},
	} {
		id, conf := NewAccount(tc.kind, tc.name, func(id string) bool { return id == tc.taken })
		if id != tc.id || conf.Label != tc.label || conf.Extends != tc.kind || !ValidProviderID(id) {
			t.Errorf("account %q of %s = %s %+v, want %s %q", tc.name, tc.kind, id, conf, tc.id, tc.label)
		}
		if dir := conf.Env[protocol.ProviderAccountEnv(tc.kind)]; dir != "~/."+tc.id {
			t.Errorf("folder of %s = %q", id, dir)
		}
	}
}

// Each account has its own conversations, and the default one does not list those of another.
func TestAccountsKeepTheirConversationsApart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, dir, name), []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	claude := func(text string) string {
		return `{"type":"user","cwd":"/work","message":{"role":"user","content":"` + text + `"}}`
	}
	write(".claude/projects/-work", "home.jsonl", claude("at home"))
	write(".claude-work/projects/-work", "work.jsonl", claude("at work"))
	const codexHome, codexWork = "0199a213-81c0-7800-8aa1-bbab2a035a53", "0199a213-81c0-7800-8aa1-bbab2a035a54"
	codex := func(id string) string {
		return `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"/work"}}`
	}
	write(".codex/sessions/2026/12/26", "rollout-2026-12-26T10-00-00-"+codexHome+".jsonl", codex(codexHome))
	write(".codex-work/sessions/2026/12/26", "rollout-2026-12-26T10-00-00-"+codexWork+".jsonl", codex(codexWork))

	cfg := protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		// A profile without an account of its own shares the conversations of the agent.
		"claude-gateway": {Extends: "claude", Env: map[string]string{"ANTHROPIC_BASE_URL": "http://127.0.0.1:1"}},
	}}
	for _, kind := range []string{"claude", "codex"} {
		id, conf := NewAccount(kind, "Work", func(string) bool { return false })
		cfg.Providers[id] = conf
	}
	r := NewRegistry(cfg)
	defer r.Close()
	for id, want := range map[string]string{"claude": "home", "claude-work": "work", "claude-gateway": "", "codex": codexHome, "codex-work": codexWork} {
		p, ok := r.Get(id)
		if !ok {
			t.Fatalf("no provider %s", id)
		}
		list, err := p.ListProviderSessions(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, s := range list {
			got += s.ProviderSessionID
			if s.Provider != id {
				t.Errorf("a conversation of %s is listed for %s", id, s.Provider)
			}
		}
		if got != want {
			t.Errorf("%s lists %q, want %q", id, got, want)
		}
	}
	p, _ := r.Get("claude-work")
	items, err := p.(HistoryReader).ReadSessionHistory(context.Background(), "work", "/work")
	if err != nil || len(items) != 1 || items[0].Text != "at work" {
		t.Errorf("the conversation of the account reads %+v, %v", items, err)
	}
	for id, want := range map[string]string{"claude": "", "claude-gateway": "", "claude-work": "~/.claude-work", "codex-work": "~/.codex-work"} {
		p, _ := r.Get(id)
		if got := p.Snapshot(context.Background()).AccountDir; got != want {
			t.Errorf("%s says its account is in %q, want %q", id, got, want)
		}
	}
}
