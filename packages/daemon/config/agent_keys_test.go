package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigOfAnEarlierVersionIsRefused(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	old := "agent_computer_use: false\nagent_max_cost_usd: 5\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(home)
	if err == nil || !strings.Contains(err.Error(), "agent_max_cost_usd is now session_max_cost_usd") {
		t.Fatalf("open = %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != old {
		t.Fatalf("the config changed: %q, %v", b, err)
	}
	if err := os.WriteFile(path, []byte("session_max_cost_usd: 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Config().SessionMaxCostUSD; got != 5 {
		t.Fatalf("session limit = %v", got)
	}
}
