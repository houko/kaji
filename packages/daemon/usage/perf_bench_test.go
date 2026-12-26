//go:build !js

package usage

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchService() *Service {
	svc := NewService(nil)
	now := time.Now().UTC()
	future5h := now.Add(3 * time.Hour).Format(time.RFC3339)
	futureWk := now.Add(4 * 24 * time.Hour).Format(time.RFC3339)
	providers := []string{"claude", "codex", "cursor", "kimi", "opencode", "openrouter", "grok", "minimax", "zai", "muse"}
	snaps := make([]protocol.UsageSnapshot, 0, len(providers))
	for i, p := range providers {
		snaps = append(snaps, protocol.UsageSnapshot{
			Provider:    p,
			Label:       p,
			Status:      "ok",
			Plan:        "Pro",
			UsedPercent: float64(10 + i*5),
			ResetAt:     future5h,
			FetchedAt:   now,
			Metrics: []protocol.UsageMetric{
				{ID: "five_hour", Label: "5-hour window", ShortLabel: "5h", UsedPercent: float64(10 + i*5), ResetAt: future5h, DurationSeconds: 18000, Summary: true},
				{ID: "weekly", Label: "7-day window", ShortLabel: "wk", UsedPercent: float64(5 + i*2), ResetAt: futureWk, DurationSeconds: 604800, Summary: true},
				{ID: "credits", Label: "Credits", Used: 42.5, Unit: "credits"},
			},
		})
	}
	svc.cached = snaps
	svc.cachedAt = now
	return svc
}

func BenchmarkSnapshot_CacheHit(b *testing.B) {
	svc := makeBenchService()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		snaps := svc.Snapshot(ctx, false)
		if len(snaps) != 10 {
			b.Fatalf("unexpected count %d", len(snaps))
		}
	}
}

func BenchmarkObserve_StreamUpdates(b *testing.B) {
	svc := makeBenchService()
	obs := Observation{
		Provider: "claude",
		Plan:     "Max",
		Windows: []protocol.UsageMetric{
			{ID: "five_hour", UsedPercent: 55.5, ResetAt: time.Now().UTC().Add(4 * time.Hour).Format(time.RFC3339)},
			{ID: "weekly", UsedPercent: 22.0},
		},
		Balances: []protocol.UsageMetric{
			{ID: "credits", Label: "Credits", Used: 50.0, Unit: "credits"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := svc.Observe(obs); !ok {
			b.Fatal("expected match")
		}
	}
}

func BenchmarkObserve_NoMatch(b *testing.B) {
	svc := makeBenchService()
	obs := Observation{
		Provider: "claude",
		Windows: []protocol.UsageMetric{
			{ID: "nonexistent_window", UsedPercent: 10},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := svc.Observe(obs); ok {
			b.Fatal("expected no match")
		}
	}
}

func BenchmarkReadJSONTokenField(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "auth.json")
	payload := `{"account":{"id":"acct-12345","email":"dev@example.com"},"tokens":{"refresh_token":"ref-abc","access_token":"tok-secret-value-1234567890"}}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tok := readJSONTokenField(path, "accessToken", "access_token", "token")
		if tok == "" {
			b.Fatal("missing token")
		}
	}
}

func BenchmarkParseAntigravityUsage(b *testing.B) {
	var groups string
	for g := range 4 {
		if g > 0 {
			groups += ","
		}
		groups += fmt.Sprintf(`{"name":"Group %d Models","buckets":[
			{"id":"g%d-5h","name":"5h Limit Remaining","window":"5h","remaining_fraction":0.65,"reset_time":"2026-12-30T12:00:00Z"},
			{"id":"g%d-wk","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.82,"reset_time":"2027-01-04T00:00:00Z"},
			{"id":"g%d-dis","name":"Extra Remaining","window":"monthly","disabled":true}
		]}`, g, g, g, g)
	}
	payload := []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[` + groups + `]}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w, err := parseAntigravityUsage(payload)
		if err != nil || len(w) != 12 {
			b.Fatalf("parse failed: %d, %v", len(w), err)
		}
	}
}

func BenchmarkDurationWindow(b *testing.B) {
	durations := []int64{18000, 604800, 86400, 7200, 300, 45}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, d := range durations {
			_ = DurationWindow(d)
		}
	}
}

func BenchmarkObserve_SameResetThenSnapshot(b *testing.B) {
	svc := makeBenchService()
	ctx := context.Background()
	// Prime resetMeta via initial Snapshot.
	_ = svc.Snapshot(ctx, false)
	sameReset := svc.cached[0].Metrics[0].ResetAt
	obs := Observation{
		Provider: "claude",
		Windows: []protocol.UsageMetric{
			{ID: "five_hour", UsedPercent: 44.0, ResetAt: sameReset},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := svc.Observe(obs); !ok {
			b.Fatal("expected match")
		}
		snaps := svc.Snapshot(ctx, false)
		if len(snaps) != 10 {
			b.Fatalf("unexpected count %d", len(snaps))
		}
	}
}

func BenchmarkAggregateLocalAgentUsage(b *testing.B) {
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	provs := []string{"claude", "codex", "cursor", "opencode"}
	for i := range 100 {
		prov := provs[i%len(provs)]
		sid := fmt.Sprintf("se-%03d", i)
		if _, err := st.SaveSession(protocol.SessionSnapshot{
			ID:       sid,
			Provider: prov,
			Status:   protocol.SessionStatusIdle,
			Usage:    &protocol.SessionUsage{InputTokens: 1000, OutputTokens: 500, TotalCostUSD: 0.05},
		}); err != nil {
			b.Fatal(err)
		}
		if err := st.SaveUsageRecord(store.UsageRecord{
			TurnID:    fmt.Sprintf("turn-%03d", i),
			SessionID: sid,
			Provider:  prov,
			Model:     "model-a",
			EndedAt:   now,
			Usage:     protocol.SessionUsage{InputTokens: 1000, OutputTokens: 500},
			CostUSD:   0.05,
		}); err != nil {
			b.Fatal(err)
		}
	}
	svc := NewService(st)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		agg := svc.aggregateLocalAgentUsage()
		if len(agg) != 4 {
			b.Fatalf("unexpected agg len=%d", len(agg))
		}
	}
}

func BenchmarkAccountOf(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		a := accountOf("tok_live_0123456789abcdef0123456789abcdef")
		c := accountOf("tok_live_0123456789abcdef0123456789abcdef", "acct_123456")
		if len(a) != 64 || len(c) != 64 {
			b.Fatal("bad digest")
		}
	}
}

func TestReadJSONTokenFieldCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(path, []byte(`{"access_token":"tok-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readJSONTokenField(path, "access_token"); got != "tok-1" {
		t.Fatalf("first read = %q, want tok-1", got)
	}
	// Modify content and advance mtime to verify invalidation even on coarse filesystems.
	if err := os.WriteFile(path, []byte(`{"access_token":"tok-2-updated"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, future, future)
	if got := readJSONTokenField(path, "access_token"); got != "tok-2-updated" {
		t.Fatalf("after update = %q, want tok-2-updated", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := readJSONTokenField(path, "access_token"); got != "" {
		t.Fatalf("after remove = %q, want empty", got)
	}
}

func TestParseAntigravityUsageFastMatchesSlow(t *testing.T) {
	payloads := [][]byte{
		[]byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Group A Models","buckets":[{"id":"a1","name":"5h Limit Remaining","window":"5h","remaining_fraction":0.25,"reset_time":"2026-12-30T12:00:00Z"},{"id":"a2","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.8,"reset_time":"1970-01-01T00:00:00Z"},{"id":"a3","name":"Extra Remaining","window":"monthly","disabled":true}]},{"name":"Group B","buckets":[{"id":"b1","name":"Weekly Remaining","window":"weekly","remaining_fraction":null,"disabled":false},{"id":"b2","name":"Weekly Remaining","window":"weekly","remaining_fraction":0.5,"reset_time":"2027-01-04T00:00:00Z"}]}]}}}`),
		[]byte(`{"status":"ERROR","error":"GEMINI_API_KEY billing"}`),
		[]byte(`{"status":"SUCCESS"}`),
	}
	for i, p := range payloads {
		fast, ok, err := parseAntigravityUsageFast(p)
		if !ok {
			t.Fatalf("case %d: expected fast path hit", i)
		}
		slow, slowErr := parseAntigravityUsageSlow(p)
		if (err != nil) != (slowErr != nil) {
			t.Fatalf("case %d: err mismatch fast=%v slow=%v", i, err, slowErr)
		}
		if err != nil {
			if err.Error() != slowErr.Error() {
				t.Fatalf("case %d: err msg mismatch %q vs %q", i, err.Error(), slowErr.Error())
			}
			continue
		}
		if len(fast) != len(slow) {
			t.Fatalf("case %d: len mismatch %d vs %d", i, len(fast), len(slow))
		}
		for j := range fast {
			if fast[j] != slow[j] {
				t.Fatalf("case %d metric %d mismatch:\nfast=%+v\nslow=%+v", i, j, fast[j], slow[j])
			}
		}
	}
}

func TestObserveResetMetaCoherence(t *testing.T) {
	svc := NewService(nil)
	now := time.Now().UTC().Truncate(time.Second)
	later := now.Add(2 * time.Hour).Format(time.RFC3339)
	sooner := now.Add(10 * time.Second).Format(time.RFC3339)
	svc.cached = []protocol.UsageSnapshot{
		{
			Provider: "claude",
			Status:   "ok",
			Metrics:  []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 10, ResetAt: later}},
		},
		{
			Provider: "codex",
			Status:   "ok",
			Metrics:  []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 20, ResetAt: later}},
		},
	}
	svc.cachedAt = now
	if _, ok := svc.freshCache(now.Add(1 * time.Second)); !ok {
		t.Fatal("expected initial cache hit")
	}
	// Observing an earlier reset on codex must keep metadata valid and expire freshCache at that earlier reset.
	if _, ok := svc.Observe(Observation{
		Provider: "codex",
		Windows:  []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 50, ResetAt: sooner}},
	}); !ok {
		t.Fatal("expected observe hit")
	}
	if _, ok := svc.freshCache(now.Add(5 * time.Second)); !ok {
		t.Fatal("expected cache hit before sooner reset")
	}
	if _, ok := svc.freshCache(now.Add(11 * time.Second)); ok {
		t.Fatal("expected cache miss after sooner reset")
	}
	// Observing the exact same ResetAt must preserve resetMetaValid without forcing recomputation.
	svc2 := makeBenchService()
	if _, ok := svc2.freshCache(svc2.cachedAt.Add(time.Second)); !ok {
		t.Fatal("expected initial cache hit")
	}
	if !svc2.resetMetaValid {
		t.Fatal("expected resetMetaValid=true after freshCache")
	}
	sameReset := svc2.cached[0].Metrics[0].ResetAt
	if _, ok := svc2.Observe(Observation{
		Provider: "claude",
		Windows:  []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 60, ResetAt: sameReset}},
	}); !ok {
		t.Fatal("expected observe hit")
	}
	if !svc2.resetMetaValid {
		t.Fatal("same-reset Observe unexpectedly invalidated resetMetaValid")
	}
}

func TestAccountOfParity(t *testing.T) {
	cases := [][]string{
		{},
		{""},
		{"tok-abc"},
		{"tok-abc", "acct-1"},
		{"a", "b", "c"},
	}
	for _, creds := range cases {
		want := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(creds, "\x00"))))
		if got := accountOf(creds...); got != want {
			t.Fatalf("accountOf(%q) = %q, want %q", creds, got, want)
		}
	}
}
