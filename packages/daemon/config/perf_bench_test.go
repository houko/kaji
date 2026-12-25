//go:build !js

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBenchConfigManager(b *testing.B) *Manager {
	b.Helper()
	home := b.TempDir()
	m, err := Open(home)
	if err != nil {
		b.Fatal(err)
	}
	_, err = m.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.Providers = map[string]protocol.ProviderUserConf{
			"claude": {BinaryPath: "/usr/local/bin/claude", DefaultModel: "claude-sonnet-4-6", Env: map[string]string{"ANTHROPIC_API_KEY": "sk-test-1"}},
			"codex":  {BinaryPath: "/usr/local/bin/codex", DefaultModel: "gpt-6-codex", Env: map[string]string{"OPENAI_API_KEY": "sk-test-2"}},
			"gemini": {BinaryPath: "/usr/local/bin/gemini", DefaultModel: "gemini-3", Env: map[string]string{"GEMINI_API_KEY": "sk-test-3"}},
		}
		c.CustomACP = []protocol.CustomACPProviderConfig{
			{ID: "custom-1", Command: "/opt/session", Env: map[string]string{"SECRET_TOKEN": "tok-1"}},
		}
	})
	if err != nil {
		b.Fatal(err)
	}
	return m
}

func BenchmarkReadConfigTree(b *testing.B) {
	m := newBenchConfigManager(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tree, err := m.ReadConfigTree()
		if err != nil || len(tree) == 0 {
			b.Fatalf("ReadConfigTree failed: %v", err)
		}
	}
}

func BenchmarkGetConfigValue(b *testing.B) {
	m := newBenchConfigManager(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		v, ok, err := m.GetConfigValue("providers.codex.default_model")
		if err != nil || !ok || v != "gpt-6-codex" {
			b.Fatalf("got %v %v %v", v, ok, err)
		}
	}
}

func BenchmarkRedactConfigValue(b *testing.B) {
	tree := map[string]any{
		"listen_addr":      "127.0.0.1:6767",
		"default_provider": "claude",
		"password_hash":    "deadbeef:cafebabe",
		"providers": map[string]any{
			"claude": map[string]any{
				"binary_path":   "/usr/local/bin/claude",
				"default_model": "sonnet",
				"api_key":       "secret-1",
				"access_token":  "secret-2",
				"env": map[string]any{
					"ANTHROPIC_API_KEY": "secret-3",
					"PATH":              "/usr/bin",
				},
			},
			"codex": map[string]any{
				"binary_path":   "/usr/local/bin/codex",
				"authorization": "Bearer xyz",
				"private_key":   "pem",
				"client_secret": "shh",
			},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := RedactConfigValue(tree)
		if out == nil {
			b.Fatal("nil")
		}
	}
}

func BenchmarkIsSensitiveKey(b *testing.B) {
	keys := []string{
		"listen_addr", "default_provider", "providers.codex.default_model", "turn_stall_minutes",
		"password_hash", "ANTHROPIC_API_KEY", "access_token", "client_secret", "Authorization", "private-key",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, k := range keys {
			_ = IsSensitiveKey(k)
		}
	}
}

func BenchmarkReadLocalCredentialForTarget(b *testing.B) {
	m := newBenchConfigManager(b)
	if _, err := m.WriteLocalCredential(); err != nil {
		b.Fatal(err)
	}
	if err := m.WritePID(PIDRecord{PID: os.Getpid(), ListenAddr: "127.0.0.1:6767", ServerID: m.ServerID(), StartedAt: time.Now().UTC()}); err != nil {
		b.Fatal(err)
	}
	home := m.HomeDir()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tok := ReadLocalCredentialForTarget(home, "ws://localhost:6767/ws")
		if tok == "" {
			b.Fatal("empty token")
		}
	}
}

func BenchmarkTailFile_4MB(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "daemon.log")
	line := "2026-12-25T12:00:00Z INFO daemon: handled session message workspace=ws-12345 latency_ms=2\n"
	content := strings.Repeat(line, 45000) // ~4MB
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		lines, err := TailFile(path, 100, 4*1024*1024)
		if err != nil || len(lines) != 100 {
			b.Fatalf("got %d lines, %v", len(lines), err)
		}
	}
}

func BenchmarkVerifyPassword(b *testing.B) {
	m := newBenchConfigManager(b)
	if err := m.SetPassword("super-secret-passphrase"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !m.VerifyPassword("super-secret-passphrase") {
			b.Fatal("expected match")
		}
	}
}

func BenchmarkUpdateConfig_NoExternalEdit(b *testing.B) {
	m := newBenchConfigManager(b)
	i := 0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		i++
		if _, err := m.UpdateConfig(func(c *protocol.DaemonConfig) {
			c.TurnStallMinutes = 15 + (i % 5)
		}); err != nil {
			b.Fatal(err)
		}
	}
	_ = fmt.Sprint(i)
}

func TestIsSensitiveKeyEdgeCases(t *testing.T) {
	wantTrue := []string{
		"password", "PASSWORD_HASH", "api_key", "api-key", "apikey", "ANTHROPIC_API_KEY",
		"private_key", "private-key", "privatekey", "access_key", "access-key", "accesskey",
		"token", "access_token", "client_secret", "Authorization", "X-Authorization",
	}
	for _, k := range wantTrue {
		if !IsSensitiveKey(k) {
			t.Errorf("IsSensitiveKey(%q) = false, want true", k)
		}
	}
	wantFalse := []string{
		"listen_addr", "default_provider", "monkey", "key", "api_url", "private_mode", "access_mode", "turn_stall_minutes",
	}
	for _, k := range wantFalse {
		if IsSensitiveKey(k) {
			t.Errorf("IsSensitiveKey(%q) = true, want false", k)
		}
	}
}

func TestConfigTreeCacheInvalidation(t *testing.T) {
	home := t.TempDir()
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	v1, ok, err := m.GetConfigValue("turn_stall_minutes")
	if err != nil || !ok {
		t.Fatalf("first GetConfigValue: %v %v %v", v1, ok, err)
	}
	if _, err := m.SetConfigValue("turn_stall_minutes", 42); err != nil {
		t.Fatal(err)
	}
	v2, ok, err := m.GetConfigValue("turn_stall_minutes")
	if err != nil || !ok || v2 != 42 {
		t.Fatalf("after SetConfigValue: %v %v %v, want 42", v2, ok, err)
	}
	// Verify returned tree mutations do not corrupt cache.
	tree, err := m.ReadConfigTree()
	if err != nil {
		t.Fatal(err)
	}
	tree["turn_stall_minutes"] = 999
	v3, _, err := m.GetConfigValue("turn_stall_minutes")
	if err != nil || v3 != 42 {
		t.Fatalf("cache mutated by caller: got %v, want 42", v3)
	}
}

func TestTailFileChunkedMatchesExactTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.log")
	var sb strings.Builder
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&sb, "line-%05d payload data here\n", i)
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := TailFile(path, 50, 4*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 50 || !strings.HasPrefix(got[0], "line-04951") || !strings.HasPrefix(got[49], "line-05000") {
		t.Fatalf("unexpected tail: len=%d first=%q last=%q", len(got), got[0], got[len(got)-1])
	}
}

func TestNormalizeLoopbackTargetEdgeCases(t *testing.T) {
	cases := map[string]string{
		"ws://localhost:6767/ws":      "localhost:6767",
		"wss://127.0.0.1:6767/ws?x=1": "localhost:6767",
		"http://[::1]:6767/health":    "localhost:6767",
		"0.0.0.0:6767":                "localhost:6767",
		"sub.localhost:8080":          "localhost:8080",
		"ws://EXAMPLE.COM:9000/ws":    "example.com:9000",
		"ws://user@localhost:6767/ws": "localhost:6767",
		"":                            "",
		"not-a-host-port":             "",
	}
	for in, want := range cases {
		if got := normalizeLoopbackTarget(in); got != want {
			t.Errorf("normalizeLoopbackTarget(%q) = %q, want %q", in, got, want)
		}
		if want != "" && !matchesLoopbackTarget(want, in) {
			t.Errorf("matchesLoopbackTarget(%q, %q) = false, want true", want, in)
		}
		if matchesLoopbackTarget("localhost:9999", in) {
			t.Errorf("matchesLoopbackTarget(localhost:9999, %q) = true, want false", in)
		}
	}
}

func TestAgentSettingsEqual(t *testing.T) {
	a := DefaultConfig()
	a.Providers = map[string]protocol.ProviderUserConf{
		"claude": {BinaryPath: "/usr/bin/claude", Env: map[string]string{"K": "V"}, Models: []protocol.ProviderProfileModel{{ID: "m1"}}},
	}
	b := a
	b.Providers = map[string]protocol.ProviderUserConf{
		"claude": {BinaryPath: "/usr/bin/claude", Env: map[string]string{"K": "V"}, Models: []protocol.ProviderProfileModel{{ID: "m1"}}},
	}
	if !agentSettingsEqual(a, b) {
		t.Fatal("expected equal agent settings")
	}
	b.Providers["claude"] = protocol.ProviderUserConf{BinaryPath: "/usr/bin/claude", Env: map[string]string{"K": "V2"}, Models: []protocol.ProviderProfileModel{{ID: "m1"}}}
	if agentSettingsEqual(a, b) {
		t.Fatal("expected unequal agent settings when env differs")
	}
}

func BenchmarkHostnamePolicy(b *testing.B) {
	m := newBenchConfigManager(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = m.HostnamePolicy()
	}
}

func BenchmarkPasswordConfigured(b *testing.B) {
	m := newBenchConfigManager(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = m.PasswordConfigured()
	}
}
