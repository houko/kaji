//go:build !js

package usage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.358 asks for this item when CLAUDE_CONFIG_DIR is the folder below.
func TestClaudeKeychainServiceOfAnAccount(t *testing.T) {
	for dir, want := range map[string]string{"": "Claude Code-credentials", "/tmp/alma3/kc/acct": "Claude Code-credentials-bb55033e"} {
		if got := claudeKeychainService(dir); got != want {
			t.Errorf("keychain item for %q = %q, want %q", dir, got, want)
		}
	}
}

func TestQuotaOfEachAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		used := map[string]string{"Bearer home": "10", "Bearer work": "80"}[r.Header.Get("Authorization")]
		if used == "" {
			http.Error(w, "unknown account", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":` + used + `,"limit_window_seconds":18000,"reset_at":4102444800}}}`))
	}))
	defer srv.Close()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("OPENAI_API_KEY", "key")
	for dir, token := range map[string]string{"codex": "home", "codex-work": "work", "codex-new": ""} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if token == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(home, dir, "auth.json"), []byte(`{"tokens":{"access_token":"`+token+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewService(nil)
	svc.endpoints.Codex = srv.URL
	svc.SetPluginFilter(func(id string) bool { return strings.HasPrefix(id, "codex-") })
	svc.SetAccounts(func() []Account {
		return []Account{
			{Provider: "codex-new", Agent: "codex", Label: "Codex · New", Dir: filepath.Join(home, "codex-new")},
			{Provider: "codex-work", Agent: "codex", Label: "Codex · Work", Dir: filepath.Join(home, "codex-work")},
		}
	})
	got := map[string]float64{}
	for _, s := range svc.Snapshot(context.Background(), true) {
		got[s.Provider] = s.UsedPercent
		if signedIn := s.Provider != "codex-new"; signedIn != (s.Status == "ok") {
			t.Errorf("%s is %s: %s", s.Provider, s.Status, s.Error)
		}
	}
	if len(got) != 3 || got["codex"] != 10 || got["codex-work"] != 80 {
		t.Errorf("used = %v, want 10 for the default account and 80 for the other", got)
	}
	// What a session on an account observes belongs to that account.
	if snap, ok := svc.Observe(Observation{Provider: "codex-work", Plan: "pro"}); ok && snap.Provider != "codex-work" {
		t.Errorf("observed for %s", snap.Provider)
	}
}
