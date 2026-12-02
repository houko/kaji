//go:build !js

package usage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUsageCollectorsRealHTTPParsing(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/claude", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("anthropic-beta") != "oauth-2025-04-20" {
			http.Error(w, "missing beta", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"five_hour": map[string]any{"utilization": 42.5, "resets_at": "2026-12-02T12:00:00Z"},
			"seven_day": map[string]any{"utilization": 18.0, "resets_at": "2026-12-08T00:00:00Z"},
		})
	})
	mux.HandleFunc("/codex", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"plan_type": "pro",
			"rate_limit": map[string]any{
				"primary_window":   map[string]any{"used_percent": 31.0, "reset_at": 1800000000, "limit_window_seconds": 18000},
				"secondary_window": map[string]any{"used_percent": 12.0, "reset_at": 1800500000},
			},
			"credits": map[string]any{"balance": 24.5},
		})
	})
	mux.HandleFunc("/cursor", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"planUsage": map[string]any{"totalSpend": 1250, "limit": 2000, "totalPercentUsed": 62.5},
		})
	})
	mux.HandleFunc("/kimi", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"usage": map[string]any{"limit": "100", "used": "25", "resetTime": "2026-12-03T00:00:00Z"},
		})
	})
	mux.HandleFunc("/opencode", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"rolling": map[string]any{"used_percent": 15.0},
			"weekly":  map[string]any{"used_percent": 40.0},
		})
	})
	mux.HandleFunc("/openrouter", func(w http.ResponseWriter, r *http.Request) {
		lim := 50.0
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"label": "team", "usage": 10.0, "usage_daily": 2.0, "usage_weekly": 5.0, "usage_monthly": 10.0, "limit": lim},
		})
	})
	mux.HandleFunc("/grok", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-XAI-Token-Auth") != "xai-grok-cli" {
			http.Error(w, "missing header", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"plan": "pro", "used_credits": 30, "total_credits": 100})
	})
	mux.HandleFunc("/minimax", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model_remains": []map[string]any{{"model_name": "M2.5", "current_interval_total_count": 100, "current_interval_usage_count": 70}},
		})
	})
	mux.HandleFunc("/zai", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"plan_name": "GLM Pro", "used": 45, "limit": 100}},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CURSOR_ACCESS_TOKEN", "cur-tok")
	t.Setenv("KIMI_TOKEN", "kimi-tok")
	t.Setenv("OPENCODE_API_KEY", "oc-tok")
	t.Setenv("OPENROUTER_API_KEY", "or-tok")
	t.Setenv("GROK_API_KEY", "grok-tok")
	t.Setenv("MINIMAX_API_KEY", "mm-tok")
	t.Setenv("ZAI_API_KEY", "zai-tok")

	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"cl-tok","subscriptionType":"max"}}`), 0o600)
	_ = os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte(`{"tokens":{"access_token":"cx-tok","account_id":"acc-1"}}`), 0o600)

	svc := NewService(nil)
	svc.endpoints = Endpoints{
		Claude:     srv.URL + "/claude",
		Codex:      srv.URL + "/codex",
		Cursor:     srv.URL + "/cursor",
		Kimi:       srv.URL + "/kimi",
		OpenCodeGo: srv.URL + "/opencode",
		OpenRouter: srv.URL + "/openrouter",
		Grok:       srv.URL + "/grok",
		MiniMax:    srv.URL + "/minimax",
		ZAI:        srv.URL + "/zai",
	}

	// Muse and Antigravity start local CLIs; they are covered by muse_test.go.
	svc.SetPluginFilter(func(pluginID string) bool { return strings.HasSuffix(pluginID, "-usage-source") })
	snaps := svc.Snapshot(context.Background(), true)
	byID := make(map[string]float64)
	for _, s := range snaps {
		if s.Provider == "codex" && (len(s.Metrics) < 2 || s.Metrics[0].ID != "five_hour" || s.Metrics[0].DurationSeconds != 18000 || s.Metrics[1].ID != "unknown_secondary") {
			t.Errorf("codex windows must be named by their reported length: %+v", s.Metrics)
		}
		if s.Provider == "claude" && (len(s.Metrics) != 2 || s.Metrics[0].ID != "five_hour" || s.Metrics[1].ID != "weekly") {
			t.Errorf("claude windows must carry merge ids: %+v", s.Metrics)
		}
		if s.Status != "ok" {
			t.Errorf("provider %s expected status ok, got %s (%s)", s.Provider, s.Status, s.Error)
		}
		byID[s.Provider] = s.UsedPercent
	}
	want := map[string]float64{
		"claude":     42.5,
		"codex":      31.0,
		"cursor":     62.5,
		"kimi":       25.0,
		"opencode":   15.0,
		"openrouter": 20.0,
		"grok":       30.0,
		"minimax":    30.0,
		"zai":        45.0,
	}
	for id, pct := range want {
		if byID[id] != pct {
			t.Errorf("provider %s usedPercent = %v, want %v", id, byID[id], pct)
		}
	}

	// Verify plugin filter hides disabled sources
	svc.SetPluginFilter(func(pluginID string) bool { return pluginID == "claude-usage-source" })
	filtered := svc.Snapshot(context.Background(), true)
	if len(filtered) != 1 || filtered[0].Provider != "claude" {
		t.Fatalf("expected only claude when filtered, got %+v", filtered)
	}
}
