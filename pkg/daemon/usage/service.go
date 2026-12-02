//go:build !js

package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
)

// Service collects real provider quota/credit snapshots across enabled usage sources
// (Claude, Codex, Cursor, OpenCode, Kimi, Grok, MiniMax, OpenRouter, ZAI) plus local daemon token/cost totals.
type Service struct {
	store    *store.Store
	mu       sync.Mutex
	cached   []protocol.UsageSnapshot
	cachedAt time.Time
	cacheTTL time.Duration
	httpCli  *http.Client
}

func NewService(st *store.Store) *Service {
	return &Service{
		store:    st,
		cacheTTL: 2 * time.Minute,
		httpCli:  &http.Client{Timeout: 6 * time.Second},
	}
}

// Snapshot returns cached or freshly collected UsageSnapshots for all usage sources.
func (s *Service) Snapshot(ctx context.Context, forceRefresh bool) []protocol.UsageSnapshot {
	s.mu.Lock()
	if !forceRefresh && len(s.cached) > 0 && time.Since(s.cachedAt) < s.cacheTTL {
		out := append([]protocol.UsageSnapshot(nil), s.cached...)
		s.mu.Unlock()
		return out
	}
	s.mu.Unlock()

	localByProv := s.aggregateLocalAgentUsage()

	var out []protocol.UsageSnapshot
	out = append(out, s.probeClaude(ctx, localByProv["claude"]))
	out = append(out, s.probeCodex(ctx, localByProv["codex"]))
	out = append(out, s.probeOpenRouter(ctx, localByProv["openrouter"]))
	out = append(out, s.probeEnvProvider("cursor", "Cursor", []string{"CURSOR_ACCESS_TOKEN", "CURSOR_TOKEN"}, localByProv["cursor"]))
	out = append(out, s.probeEnvProvider("kimi", "Kimi", []string{"KIMI_API_KEY", "KIMI_TOKEN"}, localByProv["kimi"]))
	out = append(out, s.probeEnvProvider("opencode", "OpenCode Go", []string{"OPENCODE_API_KEY"}, localByProv["opencode"]))
	out = append(out, s.probeEnvProvider("grok", "Grok", []string{"GROK_API_KEY", "XAI_API_KEY"}, localByProv["grok"]))
	out = append(out, s.probeEnvProvider("minimax", "MiniMax", []string{"MINIMAX_API_KEY"}, localByProv["minimax"]))
	out = append(out, s.probeEnvProvider("zai", "ZAI / GLM", []string{"ZAI_API_KEY", "Z_AI_API_KEY", "GLM_API_KEY"}, localByProv["zai"]))

	if demoAgg, ok := localByProv["demo"]; ok && demoAgg.sessions > 0 {
		out = append(out, protocol.UsageSnapshot{
			Provider:    "demo",
			Label:       "Demo (Local)",
			Status:      "ok",
			Plan:        "Local offline",
			InputTokens: demoAgg.inTok,
			OutputToken: demoAgg.outTok,
			CostUSD:     demoAgg.cost,
			Sessions:    demoAgg.sessions,
			Metrics: []protocol.UsageMetric{
				{Label: "Sessions", Used: float64(demoAgg.sessions), Unit: "sessions"},
				{Label: "Input tokens", Used: float64(demoAgg.inTok), Unit: "tokens"},
				{Label: "Output tokens", Used: float64(demoAgg.outTok), Unit: "tokens"},
			},
			FetchedAt: time.Now().UTC(),
		})
	}

	s.mu.Lock()
	s.cached = append([]protocol.UsageSnapshot(nil), out...)
	s.cachedAt = time.Now().UTC()
	s.mu.Unlock()
	return out
}

type localAgg struct {
	inTok    int64
	outTok   int64
	cost     float64
	sessions int
}

func (s *Service) aggregateLocalAgentUsage() map[string]localAgg {
	res := make(map[string]localAgg)
	if s.store == nil {
		return res
	}
	agents, err := s.store.ListAgents("", true)
	if err != nil {
		return res
	}
	for _, a := range agents {
		agg := res[a.Provider]
		agg.sessions++
		if a.Usage != nil {
			agg.inTok += int64(a.Usage.InputTokens)
			agg.outTok += int64(a.Usage.OutputTokens)
			agg.cost += a.Usage.TotalCostUSD
		}
		res[a.Provider] = agg
	}
	return res
}

func (s *Service) probeClaude(ctx context.Context, agg localAgg) protocol.UsageSnapshot {
	snap := protocol.UsageSnapshot{
		Provider:    "claude",
		Label:       "Claude Code",
		Status:      "unavailable",
		InputTokens: agg.inTok,
		OutputToken: agg.outTok,
		CostUSD:     agg.cost,
		Sessions:    agg.sessions,
		FetchedAt:   time.Now().UTC(),
	}
	home, _ := os.UserHomeDir()
	credPath := filepath.Join(home, ".claude", ".credentials.json")
	b, err := os.ReadFile(credPath)
	if err != nil {
		if agg.sessions > 0 {
			snap.Status = "ok"
			snap.Plan = "Local history"
			snap.Metrics = localMetrics(agg)
		} else {
			snap.Error = "No ~/.claude/.credentials.json found"
		}
		return snap
	}
	var cred struct {
		ClaudeAiOauth struct {
			AccessToken      string `json:"accessToken"`
			SubscriptionType string `json:"subscriptionType"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(b, &cred) != nil || cred.ClaudeAiOauth.AccessToken == "" {
		snap.Status = "ok"
		snap.Plan = "Configured"
		snap.Metrics = localMetrics(agg)
		return snap
	}
	snap.Plan = cred.ClaudeAiOauth.SubscriptionType
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.anthropic.com/api/oauth/usage", nil)
	req.Header.Set("Authorization", "Bearer "+cred.ClaudeAiOauth.AccessToken)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	resp, err := s.httpCli.Do(req)
	if err != nil {
		snap.Status = "ok"
		snap.Metrics = localMetrics(agg)
		return snap
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snap.Status = "ok"
		snap.Metrics = localMetrics(agg)
		return snap
	}
	var raw struct {
		FiveHour *struct {
			Utilization float64 `json:"utilization"`
			ResetsAt    string  `json:"resets_at"`
		} `json:"five_hour"`
		SevenDay *struct {
			Utilization float64 `json:"utilization"`
			ResetsAt    string  `json:"resets_at"`
		} `json:"seven_day"`
	}
	if json.NewDecoder(resp.Body).Decode(&raw) == nil {
		snap.Status = "ok"
		if raw.FiveHour != nil {
			snap.UsedPercent = raw.FiveHour.Utilization
			snap.ResetAt = raw.FiveHour.ResetsAt
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
				Label:       "5-hour window",
				UsedPercent: raw.FiveHour.Utilization,
				ResetAt:     raw.FiveHour.ResetsAt,
			})
		}
		if raw.SevenDay != nil {
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
				Label:       "7-day window",
				UsedPercent: raw.SevenDay.Utilization,
				ResetAt:     raw.SevenDay.ResetsAt,
			})
		}
	}
	return snap
}

func (s *Service) probeCodex(ctx context.Context, agg localAgg) protocol.UsageSnapshot {
	snap := protocol.UsageSnapshot{
		Provider:    "codex",
		Label:       "OpenAI Codex",
		Status:      "unavailable",
		InputTokens: agg.inTok,
		OutputToken: agg.outTok,
		CostUSD:     agg.cost,
		Sessions:    agg.sessions,
		FetchedAt:   time.Now().UTC(),
	}
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		home, _ := os.UserHomeDir()
		codexHome = filepath.Join(home, ".codex")
	}
	if _, err := os.Stat(filepath.Join(codexHome, "auth.json")); err == nil || os.Getenv("OPENAI_API_KEY") != "" {
		snap.Status = "ok"
		snap.Plan = "Codex authenticated"
		snap.Metrics = localMetrics(agg)
		return snap
	}
	if agg.sessions > 0 {
		snap.Status = "ok"
		snap.Metrics = localMetrics(agg)
	} else {
		snap.Error = "No Codex credentials found"
	}
	return snap
}

func (s *Service) probeOpenRouter(ctx context.Context, agg localAgg) protocol.UsageSnapshot {
	snap := protocol.UsageSnapshot{
		Provider:    "openrouter",
		Label:       "OpenRouter",
		Status:      "unavailable",
		InputTokens: agg.inTok,
		OutputToken: agg.outTok,
		CostUSD:     agg.cost,
		Sessions:    agg.sessions,
		FetchedAt:   time.Now().UTC(),
	}
	key := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY"))
	if key == "" {
		snap.Error = "OPENROUTER_API_KEY not set"
		return snap
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://openrouter.ai/api/v1/key", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := s.httpCli.Do(req)
	if err != nil {
		snap.Status = "error"
		snap.Error = err.Error()
		return snap
	}
	defer resp.Body.Close()
	var body struct {
		Data struct {
			Label        string   `json:"label"`
			Usage        float64  `json:"usage"`
			UsageDaily   float64  `json:"usage_daily"`
			UsageWeekly  float64  `json:"usage_weekly"`
			UsageMonthly float64  `json:"usage_monthly"`
			Limit        *float64 `json:"limit"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) == nil {
		snap.Status = "ok"
		snap.Plan = body.Data.Label
		snap.CostUSD = body.Data.Usage
		if body.Data.Limit != nil && *body.Data.Limit > 0 {
			snap.UsedPercent = 100 * body.Data.Usage / *body.Data.Limit
		}
		snap.Metrics = []protocol.UsageMetric{
			{Label: "Daily spend", Used: body.Data.UsageDaily, Unit: "usd"},
			{Label: "Weekly spend", Used: body.Data.UsageWeekly, Unit: "usd"},
			{Label: "Monthly spend", Used: body.Data.UsageMonthly, Unit: "usd"},
		}
	}
	return snap
}

func (s *Service) probeEnvProvider(id, label string, envKeys []string, agg localAgg) protocol.UsageSnapshot {
	snap := protocol.UsageSnapshot{
		Provider:    id,
		Label:       label,
		Status:      "unavailable",
		InputTokens: agg.inTok,
		OutputToken: agg.outTok,
		CostUSD:     agg.cost,
		Sessions:    agg.sessions,
		FetchedAt:   time.Now().UTC(),
	}
	for _, k := range envKeys {
		if strings.TrimSpace(os.Getenv(k)) != "" {
			snap.Status = "ok"
			snap.Plan = fmt.Sprintf("API key (%s)", k)
			snap.Metrics = localMetrics(agg)
			return snap
		}
	}
	if agg.sessions > 0 {
		snap.Status = "ok"
		snap.Plan = "Local history"
		snap.Metrics = localMetrics(agg)
	} else {
		snap.Error = "Not configured"
	}
	return snap
}

func localMetrics(agg localAgg) []protocol.UsageMetric {
	return []protocol.UsageMetric{
		{Label: "Sessions", Used: float64(agg.sessions), Unit: "sessions"},
		{Label: "Input tokens", Used: float64(agg.inTok), Unit: "tokens"},
		{Label: "Output tokens", Used: float64(agg.outTok), Unit: "tokens"},
		{Label: "Recorded cost", Used: agg.cost, Unit: "usd"},
	}
}
