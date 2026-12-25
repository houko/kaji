//go:build !js

package providers

import (
	"context"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadClaudeRateLimitUsage(t *testing.T) {
	windows := readClaudeRateLimitUsage(map[string]any{
		"rateLimitType": "five_hour",
		"utilization":   0.4213,
		"resetsAt":      float64(1800000000),
		"unifiedWindows": map[string]any{
			"seven_day":    map[string]any{"utilization": 0.25, "resetsAt": float64(1800500000)},
			"five_hour":    map[string]any{"utilization": 0.5},
			"seven_day_xx": map[string]any{"utilization": 0.9},
		},
	})
	byID := map[string]protocol.UsageMetric{}
	for _, w := range windows {
		byID[w.ID] = w
	}
	if len(byID) != 2 {
		t.Fatalf("want five_hour and weekly windows, got %+v", windows)
	}
	// The unified window wins over the top-level window of the same name.
	if got := byID["five_hour"].UsedPercent; got != 50 {
		t.Fatalf("five_hour used = %v, want 50", got)
	}
	weekly := byID["weekly"]
	if weekly.UsedPercent != 25 || weekly.ResetAt != "2027-01-21T02:53:20Z" || weekly.DurationSeconds != 7*86400 {
		t.Fatalf("unexpected weekly window: %+v", weekly)
	}

	top := readClaudeRateLimitUsage(map[string]any{"rateLimitType": "five_hour", "utilization": 0.4213, "resetsAt": float64(1800000000)})
	if len(top) != 1 || top[0].ID != "five_hour" || top[0].UsedPercent != 42.13 || top[0].ResetAt != "2027-01-15T08:00:00Z" {
		t.Fatalf("unexpected top-level window: %+v", top)
	}
	if readClaudeRateLimitUsage("nope") != nil || len(readClaudeRateLimitUsage(map[string]any{"rateLimitType": "five_hour"})) != 0 {
		t.Fatal("expected no windows for malformed or utilization-less info")
	}
}

func TestReadCodexRateLimitUsage(t *testing.T) {
	obs, ok := readCodexRateLimitUsage(map[string]any{
		"limitId":         "codex",
		"planType":        " plus ",
		"primary":         map[string]any{"usedPercent": 37.0, "windowDurationMins": 300.0, "resetsAt": 1800000000.0},
		"secondary":       map[string]any{"usedPercent": 12.0, "windowDurationMins": 10080.0},
		"individualLimit": map[string]any{"remainingPercent": 80.0},
		"credits":         map[string]any{"balance": "12.50"},
	})
	if !ok || obs.Provider != "codex" || obs.Plan != "plus" {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	if len(obs.Windows) != 3 || obs.Windows[0].ID != "five_hour" || obs.Windows[1].ID != "weekly" || obs.Windows[2].ID != "individual_limit" || obs.Windows[2].UsedPercent != 20 {
		t.Fatalf("unexpected windows: %+v", obs.Windows)
	}
	if len(obs.Balances) != 1 || obs.Balances[0].ID != "credits" || obs.Balances[0].Used != 12.5 {
		t.Fatalf("unexpected balances: %+v", obs.Balances)
	}

	scoped, _ := readCodexRateLimitUsage(map[string]any{
		"limitId":   "gpt-5 spark",
		"limitName": "Spark",
		"primary":   map[string]any{"usedPercent": 5.0},
	})
	if len(scoped.Windows) != 1 || scoped.Windows[0].ID != "limit:gpt-5%20spark:unknown_primary" || scoped.Windows[0].Summary {
		t.Fatalf("unexpected scoped window: %+v", scoped.Windows)
	}
	if _, ok := readCodexRateLimitUsage([]any{}); ok {
		t.Fatal("non-object snapshot must not parse")
	}
}

func TestProvidersForwardObservedRateLimits(t *testing.T) {
	cwd := t.TempDir()

	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "claude")})
	clSink := newRecordingSink()
	if _, err := cl.RunTurn(context.Background(), TurnRequest{Cwd: cwd, Prompt: "hi"}, clSink); err != nil {
		t.Fatalf("Claude RunTurn: %v", err)
	}
	if len(clSink.observed) != 1 || clSink.observed[0].Provider != "claude" || len(clSink.observed[0].Windows) != 2 {
		t.Fatalf("unexpected Claude observations: %+v", clSink.observed)
	}

	cx := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "codex-app-server")})
	cxSink := newRecordingSink()
	_, err := cx.RunTurn(context.Background(), TurnRequest{
		Cwd:    cwd,
		Prompt: "hi",
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return protocol.PermissionAllowOnce, nil
		},
		AskQuestion: func(_ context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			return protocol.QuestionAnswerRequest{QuestionID: req.ID, Approved: true}, nil
		},
	}, cxSink)
	if err != nil {
		t.Fatalf("Codex RunTurn: %v", err)
	}
	if len(cxSink.observed) != 1 || cxSink.observed[0].Plan != "pro" || len(cxSink.observed[0].Windows) != 2 || len(cxSink.observed[0].Balances) != 1 {
		t.Fatalf("unexpected Codex observations: %+v", cxSink.observed)
	}
}
