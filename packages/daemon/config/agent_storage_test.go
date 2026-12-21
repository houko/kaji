//go:build !js

package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestHostAgentStorage(t *testing.T) {
	home := t.TempDir()
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	const private = "private-test-provider-value"
	_, err = m.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.Providers = map[string]protocol.ProviderUserConf{"codex": {BinaryPath: "/opt/codex", Env: map[string]string{"UNUSUAL_NAME": private}}}
		c.CustomACP = []protocol.CustomACPProviderConfig{{ID: "other", Command: "other", Env: map[string]string{"PRIVATE": private}}}
		c.TerminalProfiles = []protocol.TerminalProfile{{ID: "local", Env: map[string]string{"USER_VAR": private}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.SetConfigValue("providers.codex.default_model", "selected"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.yaml", "kaji.db", "kaji.db-wal"} {
		b, err := os.ReadFile(filepath.Join(home, name))
		if os.IsNotExist(err) && name == "kaji.db-wal" {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(private)) || name == "config.yaml" && bytes.Contains(b, []byte("/opt/codex")) {
			t.Fatalf("agent data exposed in %s", name)
		}
	}
	again, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	c := again.Config()
	if c.Providers["codex"].DefaultModel != "selected" || c.Providers["codex"].Env["UNUSUAL_NAME"] != private || c.CustomACP[0].Env["PRIVATE"] != private || c.TerminalProfiles[0].Env["USER_VAR"] != private {
		t.Fatal("missing agent settings after restart")
	}
	if v, ok, err := again.GetConfigValue("providers.codex.env.UNUSUAL_NAME"); err != nil || !ok || v != "[redacted]" {
		t.Fatal("CLI exposed environment value")
	}
	before, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(home, "secrets.key"), filepath.Join(home, "saved-key")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(home); err == nil {
		t.Fatal("missing key accepted")
	}
	if _, err := os.Stat(filepath.Join(home, "secrets.key")); !os.IsNotExist(err) {
		t.Fatal("replaced a missing key")
	}
	after, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("overwrote the configuration while its host key was missing")
	}
}
