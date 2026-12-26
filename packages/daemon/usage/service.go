//go:build !js

package usage

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sync/singleflight"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Endpoints holds configurable upstream API URLs (overridable in unit tests).
type Endpoints struct {
	Claude     string
	Codex      string
	Cursor     string
	Kimi       string
	OpenCodeGo string
	OpenRouter string
	Grok       string
	MiniMax    string
	ZAI        string
}

func defaultEndpoints() Endpoints {
	return Endpoints{
		Claude:     "https://api.anthropic.com/api/oauth/usage",
		Codex:      "https://chatgpt.com/backend-api/wham/usage",
		Cursor:     "https://api2.cursor.sh/aiserver.v1.DashboardService/GetCurrentPeriodUsage",
		Kimi:       "https://api.kimi.com/coding/v1/usages",
		OpenCodeGo: "https://opencode.ai/zen/go/v1/usage",
		OpenRouter: "https://openrouter.ai/api/v1/key",
		Grok:       "https://cli-chat-proxy.grok.com/v1/billing?format=credits",
		MiniMax:    "https://api.minimax.io/v1/api/openplatform/coding_plan/remains",
		ZAI:        "https://api.z.ai/api/biz/subscription/list",
	}
}

// Service collects real provider quota/credit snapshots across all enabled usage sources
// (Claude, Codex, Cursor, OpenCode Go, Kimi, Grok, MiniMax, OpenRouter, ZAI) plus local daemon token/cost totals.
type Service struct {
	store             *store.Store
	pluginFilter      func(pluginID string) bool
	endpoints         Endpoints
	mu                sync.RWMutex
	cached            []protocol.UsageSnapshot
	cachedIdx         map[string]int
	cachedAt          time.Time
	cacheTTL          time.Duration
	resetMetaValid    bool
	resetMetaPtr      *protocol.UsageSnapshot
	resetMetaLen      int
	resetMetaCachedAt time.Time
	hasNextReset      bool
	nextResetAt       time.Time
	nextResetUTCSec   int64
	nextResetIsUTC    bool
	// accounts holds, by provider, a fingerprint of the credentials the cached reading was made with. A provider without one says nothing about its account, so its reading is never kept past a failed one.
	accounts map[string]string
	// keychainBlocked holds the keychain items the system would not hand over without asking the user.
	keychainBlocked map[string]bool
	// furtherAccounts lists the accounts besides the first of each agent, whose quota is read too.
	furtherAccounts func() []Account
	// flight joins requests for the same reading, and collecting lets one reading run at a time.
	flight     singleflight.Group
	collecting sync.Mutex
	httpCli    *http.Client
	external   func(context.Context) []protocol.UsageSnapshot
	binaries   func(name string) string
}

func NewService(st *store.Store) *Service {
	return &Service{
		store:     st,
		endpoints: defaultEndpoints(),
		cacheTTL:  2 * time.Minute,
		httpCli:   &http.Client{Timeout: 5 * time.Second},

		keychainBlocked: map[string]bool{},
	}
}

// SetPluginFilter configures a callback that checks whether a given usage-source plugin ID is enabled.
func (s *Service) SetPluginFilter(fn func(pluginID string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pluginFilter = fn
}

// Account is a further account of an agent, whose quota is read beside that of the agent's default one.
type Account struct {
	Provider string // the profile that signs in to it
	Agent    string // "claude" or "codex"
	Label    string
	Dir      string // where the agent keeps the account
}

// SetAccounts installs what lists the further accounts.
func (s *Service) SetAccounts(fn func() []Account) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.furtherAccounts = fn
}

// SetExternalSources installs plugin-contributed usage sources, collected after the built-in ones.
func (s *Service) SetExternalSources(fn func(context.Context) []protocol.UsageSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.external = fn
}

func (s *Service) isSourceEnabled(pluginID string) bool {
	s.mu.RLock()
	fn := s.pluginFilter
	s.mu.RUnlock()
	if fn == nil {
		return true
	}
	return fn(pluginID)
}

// Snapshot returns the cached UsageSnapshots while they are fresh, or reads every enabled usage source. Requests that overlap share one reading, which goes on when the client that asked for it leaves; that client gets what is cached.
func (s *Service) Snapshot(ctx context.Context, forceRefresh bool) []protocol.UsageSnapshot {
	if !forceRefresh {
		if out, ok := s.freshCache(time.Now()); ok {
			return out
		}
	}
	done := s.flight.DoChan(strconv.FormatBool(forceRefresh), func() (any, error) {
		s.collecting.Lock()
		defer s.collecting.Unlock()
		if !forceRefresh {
			// A refresh the user asked for may have ended meanwhile.
			if out, ok := s.freshCache(time.Now()); ok {
				return out, nil
			}
		}
		return s.collect(context.WithoutCancel(ctx), forceRefresh), nil
	})
	select {
	case res := <-done:
		return slices.Clone(res.Val.([]protocol.UsageSnapshot))
	case <-ctx.Done():
		s.mu.RLock()
		defer s.mu.RUnlock()
		return slices.Clone(s.cached)
	}
}

// computeResetMetaLocked precomputes the earliest window reset strictly after s.cachedAt
// so freshCache can validate cache freshness in O(1) under RLock. Caller holds s.mu.Lock().
func (s *Service) computeResetMetaLocked() {
	s.resetMetaValid = true
	s.resetMetaLen = len(s.cached)
	s.resetMetaCachedAt = s.cachedAt
	if len(s.cached) > 0 {
		s.resetMetaPtr = &s.cached[0]
	} else {
		s.resetMetaPtr = nil
	}
	s.hasNextReset = false
	s.nextResetIsUTC = false
	s.nextResetUTCSec = 0
	s.nextResetAt = time.Time{}

	cachedSec := s.cachedAt.Unix()
	allUTC := true
	var minAt time.Time
	var minSec int64
	found := false

	for i := range s.cached {
		metrics := s.cached[i].Metrics
		for j := range metrics {
			resetAt := metrics[j].ResetAt
			if resetAt == "" {
				continue
			}
			if unixSec, ok := parseRFC3339UTCSecond(resetAt); ok {
				if unixSec > cachedSec {
					if !found || unixSec < minSec {
						minSec = unixSec
						minAt = time.Unix(unixSec, 0).UTC()
						found = true
					}
				}
				continue
			}
			if at, err := time.Parse(time.RFC3339, resetAt); err == nil {
				if at.After(s.cachedAt) {
					allUTC = false
					if !found || at.Before(minAt) {
						minAt = at
						minSec = at.Unix()
						found = true
					}
				}
			}
		}
	}
	if found {
		s.hasNextReset = true
		s.nextResetAt = minAt
		s.nextResetUTCSec = minSec
		s.nextResetIsUTC = allUTC
	}
}

func (s *Service) resetMetaMatchesLocked() bool {
	if !s.resetMetaValid || s.resetMetaLen != len(s.cached) || !s.resetMetaCachedAt.Equal(s.cachedAt) {
		return false
	}
	if len(s.cached) == 0 {
		return s.resetMetaPtr == nil
	}
	return s.resetMetaPtr == &s.cached[0]
}

// freshCache returns the cached snapshots, unless they are too old or one of their windows has reset since they were read.
func (s *Service) freshCache(now time.Time) ([]protocol.UsageSnapshot, bool) {
	s.mu.RLock()
	if len(s.cached) == 0 || now.Sub(s.cachedAt) >= s.cacheTTL {
		s.mu.RUnlock()
		return nil, false
	}
	if s.resetMetaMatchesLocked() {
		if s.hasNextReset {
			if s.nextResetIsUTC {
				if s.nextResetUTCSec <= now.Unix() {
					s.mu.RUnlock()
					return nil, false
				}
			} else if !s.nextResetAt.After(now) {
				s.mu.RUnlock()
				return nil, false
			}
		}
		out := slices.Clone(s.cached)
		s.mu.RUnlock()
		return out, true
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cached) == 0 || now.Sub(s.cachedAt) >= s.cacheTTL {
		return nil, false
	}
	if !s.resetMetaMatchesLocked() {
		s.computeResetMetaLocked()
	}
	if s.hasNextReset {
		if s.nextResetIsUTC {
			if s.nextResetUTCSec <= now.Unix() {
				return nil, false
			}
		} else if !s.nextResetAt.After(now) {
			return nil, false
		}
	}
	return slices.Clone(s.cached), true
}

// collect reads every enabled usage source in parallel and caches the result.
func (s *Service) collect(ctx context.Context, forceRefresh bool) []protocol.UsageSnapshot {
	localByProv := s.aggregateLocalAgentUsage()

	type collector struct {
		pluginID string
		fn       func(context.Context) reading
		// timeout overrides the default 5s bound, for sources that start a local host.
		timeout time.Duration
	}
	collectors := []collector{
		{pluginID: "claude-usage-source", fn: func(c context.Context) reading {
			return s.probeClaude(c, Account{Provider: "claude", Label: "Claude Code"}, localByProv["claude"], forceRefresh)
		}},
		{pluginID: "codex-usage-source", fn: func(c context.Context) reading {
			return s.probeCodex(c, Account{Provider: "codex", Label: "OpenAI Codex"}, localByProv["codex"])
		}},
		{pluginID: "cursor-usage-source", fn: func(c context.Context) reading { return s.probeCursor(c, localByProv["cursor"], forceRefresh) }},
		{pluginID: "kimi-usage-source", fn: func(c context.Context) reading { return s.probeKimi(c, localByProv["kimi"]) }},
		{pluginID: "opencode-go-usage-source", fn: func(c context.Context) reading { return s.probeOpenCodeGo(c, localByProv["opencode"]) }},
		{pluginID: "openrouter-host-usage-source", fn: func(c context.Context) reading { return s.probeOpenRouter(c, localByProv["openrouter"]) }},
		{pluginID: "grok-usage-source", fn: func(c context.Context) reading { return s.probeGrok(c, localByProv["grok"]) }},
		{pluginID: "minimax-usage-source", fn: func(c context.Context) reading { return s.probeMiniMax(c, localByProv["minimax"]) }},
		{pluginID: "zai-usage-source", fn: func(c context.Context) reading { return s.probeZAI(c, localByProv["zai"]) }},
		{pluginID: "muse-provider", fn: func(c context.Context) reading { return s.probeMuse(c, localByProv["muse"]) }, timeout: 10 * time.Second},
		{pluginID: "antigravity-provider", fn: func(c context.Context) reading {
			return s.probeAntigravity(c, localByProv["antigravity"], forceRefresh)
		}, timeout: 10 * time.Second},
	}

	s.mu.RLock()
	further := s.furtherAccounts
	s.mu.RUnlock()
	if further != nil {
		for _, a := range further() {
			switch a.Agent {
			case "claude":
				collectors = append(collectors, collector{pluginID: "claude-usage-source", fn: func(c context.Context) reading { return s.probeClaude(c, a, localByProv[a.Provider], forceRefresh) }})
			case "codex":
				collectors = append(collectors, collector{pluginID: "codex-usage-source", fn: func(c context.Context) reading { return s.probeCodex(c, a, localByProv[a.Provider]) }})
			}
		}
	}

	var active []collector
	for _, col := range collectors {
		if s.isSourceEnabled(col.pluginID) {
			active = append(active, col)
		}
	}

	results := make([]reading, len(active))
	var wg sync.WaitGroup
	for i, col := range active {
		wg.Add(1)
		go func(idx int, col collector) {
			defer wg.Done()
			timeout := col.timeout
			if timeout == 0 {
				timeout = 5 * time.Second
			}
			pctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			results[idx] = col.fn(pctx)
		}(i, col)
	}
	wg.Wait()

	s.mu.Lock()
	external := s.external
	prevByProvider := make(map[string]protocol.UsageSnapshot, len(s.cached))
	for _, prev := range s.cached {
		prevByProvider[prev.Provider] = prev
	}
	now := time.Now()
	accounts := make(map[string]string, len(results))
	out := make([]protocol.UsageSnapshot, 0, len(results))
	for _, r := range results {
		if prev, ok := prevByProvider[r.Provider]; ok {
			r = r.keepWindows(prev, s.accounts[prev.Provider], now)
		}
		accounts[r.Provider] = r.account
		out = append(out, r.UsageSnapshot)
	}
	s.mu.Unlock()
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

	if external != nil {
		out = append(out, external(ctx)...)
	}

	s.mu.Lock()
	s.cached = append([]protocol.UsageSnapshot(nil), out...)
	s.cachedIdx = make(map[string]int, len(s.cached))
	for i := range s.cached {
		s.cachedIdx[s.cached[i].Provider] = i
	}
	s.cachedAt = time.Now().UTC()
	s.accounts = accounts
	s.computeResetMetaLocked()
	s.mu.Unlock()
	return out
}

// reading is what a probe found: the snapshot, and the account it is about.
type reading struct {
	protocol.UsageSnapshot
	// account is a fingerprint of the credentials the probe used, "" when it cannot tell.
	account string
}

// accountOf fingerprints credentials, so a reading can be told apart from one of another account without holding on to a secret. A renewed token counts as another account, which costs a kept reading but never shows a wrong one.
func accountOf(credentials ...string) string {
	var sum [sha256.Size]byte
	if len(credentials) == 1 {
		s := credentials[0]
		if len(s) > 0 {
			sum = sha256.Sum256(unsafe.Slice(unsafe.StringData(s), len(s)))
		} else {
			sum = sha256.Sum256(nil)
		}
	} else {
		h := sha256.New()
		var sep = [1]byte{0}
		for i, c := range credentials {
			if i > 0 {
				_, _ = h.Write(sep[:])
			}
			if len(c) > 0 {
				_, _ = h.Write(unsafe.Slice(unsafe.StringData(c), len(c)))
			}
		}
		h.Sum(sum[:0])
	}
	var out [sha256.Size * 2]byte
	hex.Encode(out[:], sum[:])
	return string(out[:])
}

// keepWindows returns r with the quota of prev when r failed for the account prev was read for and a window of prev has not reset yet. The time of the reading stays with it, and the error says why it is not newer.
func (r reading) keepWindows(prev protocol.UsageSnapshot, account string, now time.Time) reading {
	if r.Status != "error" || r.account == "" || r.account != account {
		return r
	}
	for _, m := range prev.Metrics {
		if at, ok := parseRFC3339Fast(m.ResetAt); ok && at.After(now) {
			r.Plan, r.UsedPercent, r.ResetAt, r.Metrics, r.FetchedAt = prev.Plan, prev.UsedPercent, prev.ResetAt, prev.Metrics, prev.FetchedAt
			return r
		}
	}
	return r
}

// request sends req, a request for the account's usage, and decodes the answer into out. When that fails, r becomes an error that names the reason and carries only the local totals, and request reports false.
func (s *Service) request(req *http.Request, r *reading, agg localAgg, out any) bool {
	resp, err := s.httpCli.Do(req)
	if err != nil {
		r.fail(agg, protocol.UsageErrorUnreachable, err.Error())
		return false
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		r.fail(agg, protocol.UsageErrorExpired, "The sign-in has expired")
		return false
	case http.StatusTooManyRequests:
		r.fail(agg, protocol.UsageErrorRateLimited, "The provider is limiting usage requests")
		return false
	default:
		r.fail(agg, protocol.UsageErrorUnreachable, "The provider answered "+resp.Status)
		return false
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		r.fail(agg, protocol.UsageErrorUnreachable, "The provider sent an unreadable answer: "+err.Error())
		return false
	}
	return true
}

func (r *reading) fail(agg localAgg, code, message string) {
	r.Status, r.ErrorCode, r.Error, r.Metrics = "error", code, message, localMetrics(agg)
}

type localAgg struct {
	inTok    int64
	outTok   int64
	cost     float64
	sessions int
}

func (s *Service) aggregateLocalAgentUsage() map[string]localAgg {
	res := make(map[string]localAgg, 8)
	if s.store == nil {
		return res
	}
	sessions, err := s.store.ListSessions("", true)
	if err != nil {
		return res
	}
	for i := range sessions {
		a := &sessions[i]
		agg := res[a.Provider]
		agg.sessions++
		if a.Usage != nil {
			agg.cost += a.Usage.TotalCostUSD
		}
		res[a.Provider] = agg
	}
	tokens, err := s.store.UsageTokens()
	if err != nil {
		return res
	}
	for provider, u := range tokens {
		agg := res[provider]
		agg.inTok, agg.outTok = int64(u.InputTokens), int64(u.OutputTokens)
		res[provider] = agg
	}
	return res
}

func baseSnap(id, label string, agg localAgg) reading {
	return reading{UsageSnapshot: protocol.UsageSnapshot{
		Provider:    id,
		Label:       label,
		Status:      "unavailable",
		InputTokens: agg.inTok,
		OutputToken: agg.outTok,
		CostUSD:     agg.cost,
		Sessions:    agg.sessions,
		FetchedAt:   time.Now().UTC(),
	}}
}

// claudeKeychainService is the keychain item of Claude Code's sign-in. An account in a folder of its own has its own item, named after the folder.
func claudeKeychainService(dir string) string {
	const service = "Claude Code-credentials"
	if dir == "" {
		return service
	}
	sum := sha256.Sum256([]byte(dir))
	return service + "-" + hex.EncodeToString(sum[:4])
}

func (s *Service) probeClaude(ctx context.Context, a Account, agg localAgg, force bool) reading {
	snap := baseSnap(a.Provider, a.Label, agg)
	var credBytes []byte
	if a.Dir == "" {
		home, _ := os.UserHomeDir()
		if b, err := os.ReadFile(filepath.Join(home, ".claude", ".credentials.json")); err == nil && len(b) > 0 {
			credBytes = b
		}
	}
	if len(credBytes) == 0 {
		if kc := s.keychain(ctx, claudeKeychainService(a.Dir), "", force); kc != "" {
			credBytes = []byte(kc)
		}
	}
	if len(credBytes) == 0 {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No Claude Code OAuth credentials found")
	}

	var cred struct {
		ClaudeAiOauth struct {
			AccessToken      string `json:"accessToken"`
			SubscriptionType string `json:"subscriptionType"`
			RateLimitTier    string `json:"rateLimitTier"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(credBytes, &cred) != nil || cred.ClaudeAiOauth.AccessToken == "" {
		return fallbackLocal(snap, agg, "", "Invalid Claude credentials")
	}
	if cred.ClaudeAiOauth.SubscriptionType != "" {
		snap.Plan = strings.ToUpper(cred.ClaudeAiOauth.SubscriptionType[:1]) + cred.ClaudeAiOauth.SubscriptionType[1:]
	}

	snap.account = accountOf(cred.ClaudeAiOauth.AccessToken)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.Claude, nil)
	req.Header.Set("Authorization", "Bearer "+cred.ClaudeAiOauth.AccessToken)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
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
	if s.request(req, &snap, agg, &raw) {
		snap.Status = "ok"
		if raw.FiveHour != nil {
			snap.UsedPercent = raw.FiveHour.Utilization
			snap.ResetAt = raw.FiveHour.ResetsAt
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
				ID:              "five_hour",
				Label:           "5-hour window",
				ShortLabel:      "5h",
				UsedPercent:     raw.FiveHour.Utilization,
				ResetAt:         raw.FiveHour.ResetsAt,
				DurationSeconds: 5 * 3600,
				Summary:         true,
			})
		}
		if raw.SevenDay != nil {
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
				ID:              "weekly",
				Label:           "7-day window",
				ShortLabel:      "wk",
				UsedPercent:     raw.SevenDay.Utilization,
				ResetAt:         raw.SevenDay.ResetsAt,
				DurationSeconds: 7 * 86400,
				Summary:         true,
			})
		}
	}
	return snap
}

func (s *Service) probeCodex(ctx context.Context, a Account, agg localAgg) reading {
	snap := baseSnap(a.Provider, a.Label, agg)
	codexHome := cmp.Or(a.Dir, os.Getenv("CODEX_HOME"))
	if codexHome == "" {
		home, _ := os.UserHomeDir()
		codexHome = filepath.Join(home, ".codex")
	}
	b, err := os.ReadFile(filepath.Join(codexHome, "auth.json"))
	if err != nil {
		if a.Dir == "" && os.Getenv("OPENAI_API_KEY") != "" {
			snap.Status = "ok"
			snap.Plan = "OPENAI_API_KEY"
			snap.Metrics = localMetrics(agg)
			return snap
		}
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No Codex credentials found")
	}
	var auth struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		} `json:"tokens"`
	}
	if json.Unmarshal(b, &auth) != nil || auth.Tokens.AccessToken == "" {
		snap.Status = "ok"
		snap.Plan = "Codex authenticated"
		snap.Metrics = localMetrics(agg)
		return snap
	}

	snap.account = accountOf(auth.Tokens.AccessToken, auth.Tokens.AccountID)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.Codex, nil)
	req.Header.Set("Authorization", "Bearer "+auth.Tokens.AccessToken)
	if auth.Tokens.AccountID != "" {
		req.Header.Set("ChatGPT-Account-Id", auth.Tokens.AccountID)
	}
	var raw struct {
		PlanType  string `json:"plan_type"`
		RateLimit *struct {
			PrimaryWindow   *codexWindow `json:"primary_window"`
			SecondaryWindow *codexWindow `json:"secondary_window"`
		} `json:"rate_limit"`
		Credits *struct {
			// Balance is a number or a string that holds one.
			Balance json.Number `json:"balance"`
		} `json:"credits"`
	}
	if s.request(req, &snap, agg, &raw) {
		snap.Status = "ok"
		if raw.PlanType != "" {
			snap.Plan = raw.PlanType
		} else {
			snap.Plan = "Codex"
		}
		if raw.RateLimit != nil && raw.RateLimit.PrimaryWindow != nil {
			pw := raw.RateLimit.PrimaryWindow
			snap.UsedPercent = pw.UsedPercent
			resetStr := unixToISO(pw.ResetAt)
			snap.ResetAt = resetStr
			snap.Metrics = append(snap.Metrics, pw.metric(true))
		}
		if raw.RateLimit != nil && raw.RateLimit.SecondaryWindow != nil {
			sw := raw.RateLimit.SecondaryWindow
			snap.Metrics = append(snap.Metrics, sw.metric(false))
		}
		if raw.Credits != nil {
			if balance, _ := raw.Credits.Balance.Float64(); balance > 0 {
				snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
					ID:    "credits",
					Label: "Credits balance",
					Used:  balance,
					Unit:  "credits",
				})
			}
		}
	}
	return snap
}

// codexWindow is one rate-limit slot of the ChatGPT wham/usage response.
type codexWindow struct {
	UsedPercent        float64 `json:"used_percent"`
	ResetAt            int64   `json:"reset_at"`
	LimitWindowSeconds int64   `json:"limit_window_seconds"`
}

// metric names the slot by its reported length; Codex does not always report one, and a slot without it is only an unknown limit, never evidence of a five-hour or weekly period.
func (w codexWindow) metric(primary bool) protocol.UsageMetric {
	unknown := WindowName{ID: "unknown_secondary", Label: "Secondary limit"}
	if primary {
		unknown = WindowName{ID: "unknown_primary", Label: "Primary limit"}
	}
	name := ReportedWindow(w.LimitWindowSeconds, unknown, "", "")
	return protocol.UsageMetric{
		ID:              name.ID,
		Label:           name.Label,
		ShortLabel:      name.ShortLabel,
		UsedPercent:     w.UsedPercent,
		ResetAt:         unixToISO(w.ResetAt),
		DurationSeconds: w.LimitWindowSeconds,
		Summary:         true,
	}
}

func (s *Service) probeCursor(ctx context.Context, agg localAgg, force bool) reading {
	snap := baseSnap("cursor", "Cursor", agg)
	token := firstEnv("CURSOR_ACCESS_TOKEN", "CURSOR_TOKEN")
	if token == "" {
		home, _ := os.UserHomeDir()
		for _, p := range []string{
			filepath.Join(home, ".cursor", "auth.json"),
			filepath.Join(home, ".config", "cursor", "auth.json"),
		} {
			if tok := readJSONTokenField(p, "accessToken", "access_token", "token"); tok != "" {
				token = tok
				break
			}
		}
	}
	if token == "" {
		token = s.keychain(ctx, "cursor-access-token", "cursor-user", force)
	}
	if token == "" || strings.HasPrefix(token, "cursor-safe-storage:") {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No Cursor token found")
	}

	snap.account = accountOf(token)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoints.Cursor, bytes.NewReader([]byte("{}")))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	var raw struct {
		PlanUsage *struct {
			TotalSpend       float64 `json:"totalSpend"`
			Limit            float64 `json:"limit"`
			TotalPercentUsed float64 `json:"totalPercentUsed"`
			AutoPercentUsed  float64 `json:"autoPercentUsed"`
			APIPercentUsed   float64 `json:"apiPercentUsed"`
		} `json:"planUsage"`
		BillingCycleEnd any `json:"billingCycleEnd"`
	}
	if s.request(req, &snap, agg, &raw) && raw.PlanUsage != nil {
		snap.Status = "ok"
		snap.Plan = "Cursor Plan"
		snap.UsedPercent = raw.PlanUsage.TotalPercentUsed
		if raw.PlanUsage.Limit > 0 && snap.UsedPercent == 0 {
			snap.UsedPercent = 100 * raw.PlanUsage.TotalSpend / raw.PlanUsage.Limit
		}
		snap.CostUSD = raw.PlanUsage.TotalSpend / 100.0
		snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
			Label:       "Billing period",
			Used:        raw.PlanUsage.TotalSpend / 100.0,
			Limit:       raw.PlanUsage.Limit / 100.0,
			UsedPercent: snap.UsedPercent,
			Unit:        "usd",
		})
		if raw.PlanUsage.AutoPercentUsed > 0 {
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
				Label:       "Auto pool",
				UsedPercent: raw.PlanUsage.AutoPercentUsed,
			})
		}
	}
	return snap
}

func (s *Service) probeKimi(ctx context.Context, agg localAgg) reading {
	snap := baseSnap("kimi", "Kimi", agg)
	token := firstEnv("KIMI_TOKEN", "KIMI_API_KEY")
	if token == "" {
		home, _ := os.UserHomeDir()
		credDir := filepath.Join(home, ".kimi", "credentials")
		if entries, err := os.ReadDir(credDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
					if tok := readJSONTokenField(filepath.Join(credDir, e.Name()), "access_token", "accessToken", "token"); tok != "" {
						token = tok
						break
					}
				}
			}
		}
	}
	if token == "" {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No Kimi credentials found")
	}

	snap.account = accountOf(token)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.Kimi, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	var raw struct {
		Usage *struct {
			Limit   json.Number `json:"limit"`
			Used    json.Number `json:"used"`
			ResetAt string      `json:"resetTime"`
		} `json:"usage"`
		Limits []struct {
			Detail *struct {
				Limit   json.Number `json:"limit"`
				Used    json.Number `json:"used"`
				ResetAt string      `json:"resetTime"`
				Name    string      `json:"name"`
			} `json:"detail"`
		} `json:"limits"`
	}
	if s.request(req, &snap, agg, &raw) {
		snap.Status = "ok"
		snap.Plan = "Kimi Code"
		if raw.Usage != nil {
			lim, _ := raw.Usage.Limit.Float64()
			used, _ := raw.Usage.Used.Float64()
			if lim > 0 {
				pct := clampPct(100 * used / lim)
				snap.UsedPercent = pct
				snap.ResetAt = raw.Usage.ResetAt
				snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
					Label:       "Quota",
					Used:        used,
					Limit:       lim,
					UsedPercent: pct,
					ResetAt:     raw.Usage.ResetAt,
				})
			}
		}
		for i, l := range raw.Limits {
			if l.Detail == nil {
				continue
			}
			lim, _ := l.Detail.Limit.Float64()
			used, _ := l.Detail.Used.Float64()
			if lim > 0 {
				pct := clampPct(100 * used / lim)
				lbl := l.Detail.Name
				if lbl == "" {
					lbl = fmt.Sprintf("Window %d", i+1)
				}
				if snap.UsedPercent == 0 {
					snap.UsedPercent = pct
				}
				snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
					Label:       lbl,
					Used:        used,
					Limit:       lim,
					UsedPercent: pct,
					ResetAt:     l.Detail.ResetAt,
				})
			}
		}
	}
	return snap
}

func (s *Service) probeOpenCodeGo(ctx context.Context, agg localAgg) reading {
	snap := baseSnap("opencode", "OpenCode Go", agg)
	token := firstEnv("OPENCODE_API_KEY", "OPENCODE_GO_API_KEY")
	if token == "" {
		home, _ := os.UserHomeDir()
		token = readJSONTokenField(filepath.Join(home, ".local", "share", "opencode", "auth.json"), "key", "access_token", "token")
	}
	if token == "" {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No OpenCode Go credentials found")
	}
	snap.account = accountOf(token)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.OpenCodeGo, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	var raw struct {
		Rolling *struct {
			UsedPercent float64 `json:"used_percent"`
			ResetAt     string  `json:"reset_at"`
		} `json:"rolling"`
		Weekly *struct {
			UsedPercent float64 `json:"used_percent"`
			ResetAt     string  `json:"reset_at"`
		} `json:"weekly"`
		Monthly *struct {
			UsedPercent float64 `json:"used_percent"`
			ResetAt     string  `json:"reset_at"`
		} `json:"monthly"`
	}
	if s.request(req, &snap, agg, &raw) {
		snap.Status = "ok"
		snap.Plan = "OpenCode Go"
		if raw.Rolling != nil {
			snap.UsedPercent = raw.Rolling.UsedPercent
			snap.ResetAt = raw.Rolling.ResetAt
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{Label: "Rolling", UsedPercent: raw.Rolling.UsedPercent, ResetAt: raw.Rolling.ResetAt})
		}
		if raw.Weekly != nil {
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{Label: "Weekly", UsedPercent: raw.Weekly.UsedPercent, ResetAt: raw.Weekly.ResetAt})
		}
		if raw.Monthly != nil {
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{Label: "Monthly", UsedPercent: raw.Monthly.UsedPercent, ResetAt: raw.Monthly.ResetAt})
		}
	}
	return snap
}

func (s *Service) probeOpenRouter(ctx context.Context, agg localAgg) reading {
	snap := baseSnap("openrouter", "OpenRouter", agg)
	key := firstEnv("OPENROUTER_API_KEY")
	if key == "" {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "OPENROUTER_API_KEY not set")
	}
	snap.account = accountOf(key)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.OpenRouter, nil)
	req.Header.Set("Authorization", "Bearer "+key)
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
	if s.request(req, &snap, agg, &body) {
		snap.Status = "ok"
		snap.Plan = body.Data.Label
		snap.CostUSD = body.Data.Usage
		if body.Data.Limit != nil && *body.Data.Limit > 0 {
			snap.UsedPercent = clampPct(100 * body.Data.Usage / *body.Data.Limit)
		}
		snap.Metrics = []protocol.UsageMetric{
			{Label: "Daily spend", Used: body.Data.UsageDaily, Unit: "usd"},
			{Label: "Weekly spend", Used: body.Data.UsageWeekly, Unit: "usd"},
			{Label: "Monthly spend", Used: body.Data.UsageMonthly, Unit: "usd"},
		}
	}
	return snap
}

func (s *Service) probeGrok(ctx context.Context, agg localAgg) reading {
	snap := baseSnap("grok", "Grok", agg)
	token := firstEnv("GROK_API_KEY", "XAI_API_KEY")
	if token == "" {
		home, _ := os.UserHomeDir()
		token = readJSONTokenField(filepath.Join(home, ".grok", "auth.json"), "access_token", "token")
	}
	if token == "" {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No Grok credentials found")
	}
	snap.account = accountOf(token)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.Grok, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-XAI-Token-Auth", "xai-grok-cli")
	var raw struct {
		UsedCredits  float64 `json:"used_credits"`
		TotalCredits float64 `json:"total_credits"`
		Plan         string  `json:"plan"`
	}
	if s.request(req, &snap, agg, &raw) {
		snap.Status = "ok"
		snap.Plan = raw.Plan
		if raw.TotalCredits > 0 {
			snap.UsedPercent = clampPct(100 * raw.UsedCredits / raw.TotalCredits)
			snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
				Label:       "Monthly credits",
				Used:        raw.UsedCredits,
				Limit:       raw.TotalCredits,
				UsedPercent: snap.UsedPercent,
				Unit:        "credits",
			})
		}
	}
	return snap
}

func (s *Service) probeMiniMax(ctx context.Context, agg localAgg) reading {
	snap := baseSnap("minimax", "MiniMax", agg)
	token := firstEnv("MINIMAX_API_KEY")
	if token == "" {
		home, _ := os.UserHomeDir()
		token = readJSONTokenField(filepath.Join(home, ".mmx", "credentials.json"), "access_token", "token")
	}
	if token == "" {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No MiniMax credentials found")
	}
	snap.account = accountOf(token)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.MiniMax, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	var raw struct {
		ModelRemains []struct {
			ModelName string  `json:"model_name"`
			Total     float64 `json:"current_interval_total_count"`
			Remaining float64 `json:"current_interval_usage_count"`
		} `json:"model_remains"`
	}
	if s.request(req, &snap, agg, &raw) {
		snap.Status = "ok"
		snap.Plan = "MiniMax Coding Plan"
		for _, m := range raw.ModelRemains {
			if m.Total > 0 {
				used := m.Total - m.Remaining
				pct := clampPct(100 * used / m.Total)
				if pct > snap.UsedPercent {
					snap.UsedPercent = pct
				}
				snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
					Label:       m.ModelName,
					Used:        used,
					Limit:       m.Total,
					UsedPercent: pct,
				})
			}
		}
	}
	return snap
}

func (s *Service) probeZAI(ctx context.Context, agg localAgg) reading {
	snap := baseSnap("zai", "ZAI / GLM", agg)
	token := firstEnv("ZAI_API_KEY", "Z_AI_API_KEY", "GLM_API_KEY")
	if token == "" {
		xdg := os.Getenv("XDG_CONFIG_HOME")
		if xdg == "" {
			home, _ := os.UserHomeDir()
			xdg = filepath.Join(home, ".config")
		}
		token = readJSONTokenField(filepath.Join(xdg, "glm-acp-agent", "credentials.json"), "api_key", "access_token", "token")
	}
	if token == "" {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No ZAI / GLM credentials found")
	}
	snap.account = accountOf(token)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.ZAI, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	var raw struct {
		Data []struct {
			PlanName string  `json:"plan_name"`
			Used     float64 `json:"used"`
			Limit    float64 `json:"limit"`
		} `json:"data"`
	}
	if s.request(req, &snap, agg, &raw) {
		snap.Status = "ok"
		if len(raw.Data) > 0 {
			d := raw.Data[0]
			snap.Plan = d.PlanName
			if d.Limit > 0 {
				snap.UsedPercent = clampPct(100 * d.Used / d.Limit)
				snap.Metrics = append(snap.Metrics, protocol.UsageMetric{
					Label:       d.PlanName,
					Used:        d.Used,
					Limit:       d.Limit,
					UsedPercent: snap.UsedPercent,
				})
			}
		}
	}
	return snap
}

// keychain reads a sign-in from the macOS keychain. The system may ask the user before it hands an item over, so an item that was refused is read again only when the user asked for a refresh.
func (s *Service) keychain(ctx context.Context, service, account string, force bool) string {
	s.mu.Lock()
	blocked := s.keychainBlocked[service]
	s.mu.Unlock()
	if blocked && !force {
		return ""
	}
	secret, blocked := readMacOSKeychain(ctx, service, account)
	s.mu.Lock()
	s.keychainBlocked[service] = blocked
	s.mu.Unlock()
	return secret
}

func fallbackLocal(snap reading, agg localAgg, code, errMsg string) reading {
	if agg.sessions > 0 {
		snap.Status = "ok"
		snap.Plan = protocol.UsagePlanLocalHistory
		snap.Metrics = localMetrics(agg)
	} else {
		snap.Error = errMsg
		snap.ErrorCode = code
	}
	return snap
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

type jsonTokenCacheKey struct {
	path  string
	k0    string
	k1    string
	k2    string
	extra string
	nkeys int
}

func makeJSONTokenCacheKey(path string, keys []string) jsonTokenCacheKey {
	ck := jsonTokenCacheKey{path: path, nkeys: len(keys)}
	switch len(keys) {
	case 0:
	case 1:
		ck.k0 = keys[0]
	case 2:
		ck.k0, ck.k1 = keys[0], keys[1]
	case 3:
		ck.k0, ck.k1, ck.k2 = keys[0], keys[1], keys[2]
	default:
		ck.k0, ck.k1, ck.k2 = keys[0], keys[1], keys[2]
		ck.extra = strings.Join(keys[3:], "\x00")
	}
	return ck
}

type jsonTokenCacheEntry struct {
	size    int64
	modNano int64
	token   string
}

var (
	jsonTokenCacheMu sync.RWMutex
	jsonTokenCache   = make(map[jsonTokenCacheKey]jsonTokenCacheEntry, 16)
)

func readJSONTokenField(path string, keys ...string) string {
	size, modNano, isDir, ok := statFileMeta(path)
	if !ok || isDir {
		return ""
	}
	ck := makeJSONTokenCacheKey(path, keys)
	jsonTokenCacheMu.RLock()
	cached, found := jsonTokenCache[ck]
	jsonTokenCacheMu.RUnlock()
	if found && cached.size == size && cached.modNano == modNano {
		return cached.token
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var m map[string]any
	tok := ""
	if json.Unmarshal(b, &m) == nil {
		tok = findTokenInMap(m, keys...)
	}
	jsonTokenCacheMu.Lock()
	if len(jsonTokenCache) >= 128 {
		clear(jsonTokenCache)
	}
	jsonTokenCache[ck] = jsonTokenCacheEntry{size: size, modNano: modNano, token: tok}
	jsonTokenCacheMu.Unlock()
	return tok
}

// parseRFC3339UTCSecond parses YYYY-MM-DDTHH:MM:SSZ directly into Unix seconds
// using Howard Hinnant's civil-from-days formula, with zero allocations.
func parseRFC3339UTCSecond(s string) (int64, bool) {
	if len(s) != 20 || s[4] != '-' || s[7] != '-' || (s[10] != 'T' && s[10] != 't') || s[13] != ':' || s[16] != ':' || (s[19] != 'Z' && s[19] != 'z') {
		return 0, false
	}
	year, ok1 := parseDigits4(s[0], s[1], s[2], s[3])
	mon, ok2 := parseDigits2(s[5], s[6])
	day, ok3 := parseDigits2(s[8], s[9])
	hour, ok4 := parseDigits2(s[11], s[12])
	min, ok5 := parseDigits2(s[14], s[15])
	sec, ok6 := parseDigits2(s[17], s[18])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || mon < 1 || mon > 12 || day < 1 || day > 31 || hour > 23 || min > 59 || sec > 59 {
		return 0, false
	}
	// Validate days in month.
	maxDay := 31
	switch mon {
	case 4, 6, 9, 11:
		maxDay = 30
	case 2:
		if (year%4 == 0 && year%100 != 0) || year%400 == 0 {
			maxDay = 29
		} else {
			maxDay = 28
		}
	}
	if day > maxDay {
		return 0, false
	}
	y := int64(year)
	m := int64(mon)
	if m <= 2 {
		y--
	}
	era := y / 400
	if y < 0 {
		era = (y - 399) / 400
	}
	yoe := y - era*400
	var mp int64
	if m > 2 {
		mp = m - 3
	} else {
		mp = m + 9
	}
	doy := (153*mp+2)/5 + int64(day) - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	days := era*146097 + doe - 719468
	return days*86400 + int64(hour)*3600 + int64(min)*60 + int64(sec), true
}

// parseRFC3339Fast parses standard YYYY-MM-DDTHH:MM:SSZ timestamps without allocation,
// falling back to time.Parse(time.RFC3339, s) for fractional seconds or timezone offsets.
func parseRFC3339Fast(s string) (time.Time, bool) {
	if len(s) == 0 {
		return time.Time{}, false
	}
	if sec, ok := parseRFC3339UTCSecond(s); ok {
		return time.Unix(sec, 0).UTC(), true
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

func parseDigits2(a, b byte) (int, bool) {
	if a < '0' || a > '9' || b < '0' || b > '9' {
		return 0, false
	}
	return int(a-'0')*10 + int(b-'0'), true
}

func parseDigits4(a, b, c, d byte) (int, bool) {
	hi, ok1 := parseDigits2(a, b)
	lo, ok2 := parseDigits2(c, d)
	if !ok1 || !ok2 {
		return 0, false
	}
	return hi*100 + lo, true
}

func findTokenInMap(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	for _, v := range m {
		if sub, ok := v.(map[string]any); ok {
			if tok := findTokenInMap(sub, keys...); tok != "" {
				return tok
			}
		}
	}
	return ""
}

func unixToISO(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).UTC().Format(time.RFC3339)
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func localMetrics(agg localAgg) []protocol.UsageMetric {
	return []protocol.UsageMetric{
		{Label: "Sessions", Used: float64(agg.sessions), Unit: "sessions"},
		{Label: "Input tokens", Used: float64(agg.inTok), Unit: "tokens"},
		{Label: "Output tokens", Used: float64(agg.outTok), Unit: "tokens"},
		{Label: "Recorded cost", Used: agg.cost, Unit: "usd"},
	}
}
