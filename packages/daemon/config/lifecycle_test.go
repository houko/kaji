//go:build !js

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDefaultPairing(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, offer := mgr.Config(), mgr.PairingOffer("")
	if !cfg.RequireProtected || cfg.ListenAddr != "127.0.0.1:6767" || offer.DirectURL != "ws://127.0.0.1:6767/ws" || offer.DaemonPublicKey == "" {
		t.Fatalf("fresh host must keep loopback: %+v %+v", cfg, offer)
	}
	if got := mgr.PairingOffer("192.168.1.42:6767"); got.DirectURL != "ws://192.168.1.42:6767/ws" {
		t.Fatalf("offer for a LAN address = %+v", got)
	}
}

// Every config.yaml written before the relay was removed holds its keys, and edits decode strictly.
func TestRetiredRelayKeys(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	old := "listen_addr: 127.0.0.1:7000\nrelay_enabled: true\nrelay_url: wss://relay.example.test/ws\nrelay_use_tls: true\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok, err := mgr.GetConfigValue("relay_url"); err != nil || ok {
		t.Fatalf("retired key is still shown: %v %v", v, err)
	}
	cfg, err := mgr.SetConfigValue("default_provider", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "127.0.0.1:7000" || cfg.DefaultProvider != "codex" {
		t.Fatalf("config = %+v", cfg)
	}
	if b, err := os.ReadFile(path); err != nil || strings.Contains(string(b), "relay") {
		t.Fatalf("edit kept the retired keys: %v\n%s", err, b)
	}
	if _, err := mgr.SetConfigValue("relay_enabled", true); err == nil {
		t.Fatal("a retired key must be rejected")
	}
}

func TestDottedConfigEdits(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := mgr.SetConfigValue("enable_terminal_agent_hooks", ParseConfigScalar("true"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EnableTerminalAgentHooks || !mgr.Config().EnableTerminalAgentHooks {
		t.Fatal("enable_terminal_agent_hooks was not applied")
	}

	cfg, err = mgr.SetConfigValue("providers.claude.binary_path", "/opt/claude")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers["claude"].BinaryPath != "/opt/claude" {
		t.Fatalf("nested provider value not set: %+v", cfg.Providers)
	}
	v, ok, err := mgr.GetConfigValue("providers.claude.binary_path")
	if err != nil || !ok || v != "/opt/claude" {
		t.Fatalf("get nested = %v %v %v", v, ok, err)
	}

	// Reopening reads the same persisted value.
	again, err := Open(mgr.HomeDir())
	if err != nil {
		t.Fatal(err)
	}
	if !again.Config().EnableTerminalAgentHooks {
		t.Fatal("edit was not persisted")
	}

	if _, err := mgr.SetConfigValue("no_such_key", 1); err == nil {
		t.Fatal("unknown keys must be rejected")
	}
	if _, err := mgr.SetConfigValue("enable_terminal_agent_hooks", "not-a-bool"); err == nil {
		t.Fatal("type mismatches must be rejected")
	}
	if !mgr.Config().EnableTerminalAgentHooks {
		t.Fatal("a rejected edit must leave the config untouched")
	}
	if _, err := mgr.SetConfigValue("password_hash", "x"); err == nil {
		t.Fatal("password_hash must only change through set-password")
	}

	cfg, err = mgr.UnsetConfigValue("enable_terminal_agent_hooks")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnableTerminalAgentHooks != DefaultConfig().EnableTerminalAgentHooks {
		t.Fatal("unset did not restore the default")
	}
	if _, ok, _ := mgr.GetConfigValue("enable_terminal_agent_hooks"); ok {
		t.Fatal("enable_terminal_agent_hooks should be unset")
	}
}

func TestConfigRedaction(t *testing.T) {
	if !IsSensitiveKey("password_hash") || !IsSensitiveKey("speech.api_key") || IsSensitiveKey("listen_addr") {
		t.Fatal("sensitive key detection is wrong")
	}
	got := RedactConfigValue(map[string]any{"password_hash": "abc", "nested": map[string]any{"token": "t", "ok": 1}})
	m := got.(map[string]any)
	if m["password_hash"] != "[redacted]" || m["nested"].(map[string]any)["token"] != "[redacted]" || m["nested"].(map[string]any)["ok"] != 1 {
		t.Fatalf("redaction failed: %v", got)
	}
	if v := ParseConfigScalar("[a, b]"); fmt.Sprint(v) != "[a b]" {
		t.Fatalf("list scalar parsed as %v", v)
	}
	if v := ParseConfigScalar("hello world"); v != "hello world" {
		t.Fatalf("plain string parsed as %v", v)
	}
}

func TestLogFileRotationAndTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), DaemonLogName)
	lf, err := OpenLogFile(path, 30)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if _, err := fmt.Fprintf(lf, "line %d\n", i); err != nil {
			t.Fatal(err)
		}
	}
	if err := lf.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("expected a rotated backup: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 30 {
		t.Fatalf("active log grew past its limit: %d bytes", info.Size())
	}
	lines, err := TailFile(path, 2, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(lines, ",") != "line 8,line 9" {
		t.Fatalf("tail = %v", lines)
	}
	// A byte window that cuts a line drops the partial first line.
	lines, err = TailFile(path, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "line ") {
			t.Fatalf("partial line leaked into tail: %q", l)
		}
	}
	if lines, err := TailFile(filepath.Join(t.TempDir(), "missing.log"), 5, 100); err != nil || lines != nil {
		t.Fatalf("missing file tail = %v, %v", lines, err)
	}
}

// `kaji daemon set-password` writes config.yaml from its own process, and a daemon that saves a setting before it reloads must not bring the old password back.
func TestPasswordSetByAnotherProcessIsKept(t *testing.T) {
	t.Setenv("KAJI_PASSWORD", "")
	t.Setenv("PASEO_PASSWORD", "")
	home := t.TempDir()
	daemon, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	cli, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	saveSetting := func(mode protocol.KeepAwakeMode) {
		t.Helper()
		if _, err := daemon.UpdateConfig(func(c *protocol.DaemonConfig) { c.KeepAwake = mode }); err != nil {
			t.Fatal(err)
		}
	}
	if err := cli.SetPassword("s3cret"); err != nil {
		t.Fatal(err)
	}
	saveSetting(protocol.KeepAwakeOff)
	saved, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]*Manager{"daemon": daemon, "config.yaml": saved} {
		if !m.PasswordConfigured() || !m.VerifyPassword("s3cret") || m.VerifyPassword("other") {
			t.Errorf("%s lost the password", name)
		}
	}
	if saved.Config().KeepAwake != protocol.KeepAwakeOff {
		t.Fatalf("keep_awake = %s", saved.Config().KeepAwake)
	}
	if err := cli.SetPassword(""); err != nil {
		t.Fatal(err)
	}
	saveSetting(protocol.KeepAwakeSession)
	if daemon.PasswordConfigured() {
		t.Fatal("the daemon brought a removed password back")
	}
}
