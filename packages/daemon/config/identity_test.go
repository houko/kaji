//go:build !js

package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The paired devices know the daemon by these two files, so one that cannot be read is an error and never replaced.
func TestDamagedIdentityIsNotReplaced(t *testing.T) {
	for _, name := range []string{"server-id", "daemon-keypair.json"} {
		home := t.TempDir()
		mgr, err := Open(home)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(home, name)
		good, err := os.ReadFile(path)
		if err != nil || len(good) == 0 {
			t.Fatalf("%s after the first start: %q, %v", name, good, err)
		}
		again, err := Open(home)
		if err != nil || again.ServerID() != mgr.ServerID() || again.KeyPair() != mgr.KeyPair() {
			t.Fatalf("the identity changed between starts: %v", err)
		}

		damaged := map[string]string{"empty": "", "blank": "\n"}
		if name == "daemon-keypair.json" {
			damaged["cut off"] = string(good[:len(good)/2])
			damaged["no key"] = "{}"
			damaged["short key"] = `{"secretKey":"AAAA"}`
		}
		for what, data := range damaged {
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(home); err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("%s %s: error = %v", what, name, err)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != data {
				t.Errorf("%s %s was changed to %q, %v", what, name, b, err)
			}
		}

		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			continue
		}
		if err := os.WriteFile(path, good, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(home); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("unreadable %s: error = %v", name, err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != string(good) {
			t.Errorf("unreadable %s was changed to %q, %v", name, b, err)
		}
	}
}
