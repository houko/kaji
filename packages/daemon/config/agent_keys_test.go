package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const oldKeysConfig = `agent_computer_use: true
agent_max_cost_usd: 5
child_agent_default_budget:
    cost_usd: 2
child_agent_model:
    provider: claude
    model: haiku
`

func writeOldConfig(t *testing.T, content string) (home, path string) {
	t.Helper()
	home = t.TempDir()
	path = filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, path
}

func TestConfigOfAnEarlierVersionIsMigrated(t *testing.T) {
	home, path := writeOldConfig(t, oldKeysConfig)
	check := func(m *Manager) {
		t.Helper()
		c := m.Config()
		if !c.SessionComputerUse || c.SessionMaxCostUSD != 5 || c.ChildSessionDefaultBudget.CostUSD != 2 || c.ChildSessionModel.Provider != "claude" || c.ChildSessionModel.Model != "haiku" {
			t.Fatalf("migrated config = %+v", c)
		}
	}
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	check(m)
	if v, ok, err := m.GetConfigValue("session_max_cost_usd"); err != nil || !ok || v != 5 {
		t.Fatalf("session_max_cost_usd = %v, %v, %v", v, ok, err)
	}
	// Until the daemon accepted the database the user may still have to go back to the earlier version, which needs its names.
	if b, err := os.ReadFile(path); err != nil || string(b) != oldKeysConfig {
		t.Fatalf("opening changed the config: %q, %v", b, err)
	}
	if err := m.SaveMigrated(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := yaml.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	for _, k := range renamedKeys {
		if _, ok := saved[k[0]]; ok {
			t.Errorf("%s is still in the config", k[0])
		}
		if _, ok := saved[k[1]]; !ok {
			t.Errorf("%s is missing from the config", k[1])
		}
	}
	if m, err = Open(home); err != nil {
		t.Fatal(err)
	}
	check(m)
}

func TestPresentNamesWinOverOldOnes(t *testing.T) {
	home, _ := writeOldConfig(t, "agent_max_cost_usd: 5\nsession_max_cost_usd: 7\n")
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Config().SessionMaxCostUSD; got != 7 {
		t.Fatalf("limit = %v, want 7", got)
	}
}

func TestEditingAnOldConfigKeepsItsSettings(t *testing.T) {
	home, path := writeOldConfig(t, "agent_max_cost_usd: 5\n")
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetConfigValue("turn_retries", 3); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), "agent_max_cost_usd") || !strings.Contains(string(b), "session_max_cost_usd: 5") {
		t.Fatalf("config = %q, %v", b, err)
	}
}
