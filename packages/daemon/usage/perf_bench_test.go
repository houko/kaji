//go:build !js

package usage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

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
