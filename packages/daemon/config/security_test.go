//go:build !js

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestHostnamePolicyMergesEnv(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateConfig(func(c *protocol.DaemonConfig) { c.Hostnames = []string{".example.com"} }); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_HOSTNAMES", "box.lan, .example.com")
	allowAny, patterns := m.HostnamePolicy()
	if allowAny || len(patterns) != 2 || patterns[0] != ".example.com" || patterns[1] != "box.lan" {
		t.Fatalf("HostnamePolicy = %v, %v", allowAny, patterns)
	}
	t.Setenv("KAJI_HOSTNAMES", "true")
	if allowAny, _ := m.HostnamePolicy(); !allowAny {
		t.Fatal("KAJI_HOSTNAMES=true must allow any host")
	}
	t.Setenv("PASEO_CORS_ORIGINS", "https://a.test,https://b.test")
	if got := m.CORSAllowedOrigins(); len(got) != 2 {
		t.Fatalf("CORSAllowedOrigins = %v", got)
	}
}

func TestLocalCredentialLifecycle(t *testing.T) {
	home := t.TempDir()
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := m.WriteLocalCredential()
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(home, localCredentialFile))
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("credential mode %o, want 600", perm)
	}
	if ReadLocalCredential(home) != tok || !MatchesLocalCredential(tok, tok) || MatchesLocalCredential(tok, tok+"x") {
		t.Fatal("credential round trip failed")
	}
	if err := m.WritePID(PIDRecord{PID: os.Getpid(), ListenAddr: "127.0.0.1:6767"}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"ws://127.0.0.1:6767/ws", "ws://localhost:6767/ws", "http://[::1]:6767/hooks/activity", "localhost:6767"} {
		if ReadLocalCredentialForTarget(home, target) != tok {
			t.Errorf("credential not offered to %s", target)
		}
	}
	for _, target := range []string{"ws://127.0.0.1:7000/ws", "ws://example.com:6767/ws", ""} {
		if ReadLocalCredentialForTarget(home, target) != "" {
			t.Errorf("credential offered to %s", target)
		}
	}
	m.DeleteLocalCredential()
	if ReadLocalCredential(home) != "" {
		t.Fatal("credential survived delete")
	}
}

func TestInstanceLock(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lock, err := m.AcquireLock()
	if err != nil {
		t.Fatal(err)
	}
	if !m.LockHeld() {
		t.Fatal("LockHeld false while locked")
	}
	if _, err := m.AcquireLock(); err == nil {
		t.Fatal("lock acquired twice")
	}
	lock.Release()
	if m.LockHeld() {
		t.Fatal("LockHeld true after release")
	}
	again, err := m.AcquireLock()
	if err != nil {
		t.Fatal(err)
	}
	again.Release()
}
