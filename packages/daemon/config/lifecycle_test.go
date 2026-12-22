//go:build !js

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultRelayPairing(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := mgr.Config()
	offer := mgr.PairingOffer("")
	if cfg.RelayEnabled || !cfg.RelayUseTLS || !cfg.RequireProtected || cfg.ListenAddr != "127.0.0.1:6767" || offer.RelayURL != "" || offer.DaemonPublicKey == "" {
		t.Fatal("fresh host must keep loopback and avoid the public relay")
	}
	if _, err := mgr.SetConfigValue("relay_enabled", true); err != nil {
		t.Fatal(err)
	}
	offer = mgr.PairingOffer("")
	if offer.RelayURL == "" || offer.DirectURL != "" {
		t.Fatal("opt-in relay offer must omit loopback")
	}
	if got := mgr.PairingOffer("192.168.1.42:6767"); got.DirectURL != "ws://192.168.1.42:6767/ws" || got.RelayURL != offer.RelayURL {
		t.Fatal("a reachable direct address must keep the relay fallback")
	}
	if _, err := mgr.SetConfigValue("relay_enabled", false); err != nil {
		t.Fatal(err)
	}
	again, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.PairingOffer(""); got.RelayURL != "" || got.DirectURL == "" {
		t.Fatal("explicit opt-out did not survive restart")
	}
}

func TestDottedConfigEdits(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := mgr.SetConfigValue("relay_enabled", ParseConfigScalar("true"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.RelayEnabled || !mgr.Config().RelayEnabled {
		t.Fatal("relay_enabled was not applied")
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
	if !again.Config().RelayEnabled {
		t.Fatal("edit was not persisted")
	}

	if _, err := mgr.SetConfigValue("no_such_key", 1); err == nil {
		t.Fatal("unknown keys must be rejected")
	}
	if _, err := mgr.SetConfigValue("relay_enabled", "not-a-bool"); err == nil {
		t.Fatal("type mismatches must be rejected")
	}
	if !mgr.Config().RelayEnabled {
		t.Fatal("a rejected edit must leave the config untouched")
	}
	if _, err := mgr.SetConfigValue("password_hash", "x"); err == nil {
		t.Fatal("password_hash must only change through set-password")
	}

	cfg, err = mgr.UnsetConfigValue("relay_enabled")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RelayEnabled != DefaultConfig().RelayEnabled {
		t.Fatal("unset did not restore the default")
	}
	if _, ok, _ := mgr.GetConfigValue("relay_enabled"); ok {
		t.Fatal("relay_enabled should be unset")
	}
}

func TestConfigRedaction(t *testing.T) {
	if !IsSensitiveKey("password_hash") || !IsSensitiveKey("speech.api_key") || IsSensitiveKey("relay_url") {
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
