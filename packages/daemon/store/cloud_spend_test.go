//go:build !js

package store

import (
	"testing"
	"time"
)

func TestCloudSpendKeepsWhatDestroyedNodesCost(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	set := func(node string, after time.Duration, hourly float64) {
		t.Helper()
		if err := st.SetCloudRate(node, "aws", start.Add(after), hourly); err != nil {
			t.Fatal(err)
		}
	}
	set("a", 0, 0.1)
	set("a", time.Hour, 0.1) // unchanged
	set("a", 2*time.Hour, 0.01)
	set("a", 3*time.Hour, 0)
	set("a", 4*time.Hour, 0) // already ended
	set("b", 0, 0.2)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	spans, err := st.ListCloudSpend(start)
	if err != nil {
		t.Fatal(err)
	}
	cost := map[string]float64{}
	for _, s := range spans {
		end := s.End
		if end.IsZero() {
			end = start.Add(5 * time.Hour)
		}
		cost[s.NodeID] += end.Sub(s.Start).Hours() * s.HourlyUSD
	}
	if len(spans) != 3 || cost["a"] < 0.2099 || cost["a"] > 0.2101 || cost["b"] < 0.999 || cost["b"] > 1.001 {
		t.Fatalf("spans = %+v, cost = %v", spans, cost)
	}
	if spans, err = st.ListCloudSpend(start.Add(4 * time.Hour)); err != nil || len(spans) != 1 || spans[0].NodeID != "b" || spans[0].Provider != "aws" {
		t.Fatalf("later spans = %+v %v", spans, err)
	}
}

// An update in the middle of a day keeps what the day has cost, and imports it once.
func TestCloudSpendTakesOverCharges(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	if _, err := st.db.Exec(`CREATE TABLE cloud_charges (node_id TEXT PRIMARY KEY, provider TEXT NOT NULL, hourly_usd REAL NOT NULL, started_at INTEGER NOT NULL, ended_at INTEGER NOT NULL DEFAULT 0);
		INSERT INTO cloud_charges VALUES ('gone', 'gcp', 0.5, ?, ?), ('runs', 'aws', 0.1, ?, 0)`, start.UnixNano(), start.Add(time.Hour).UnixNano(), start.UnixNano()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if st, err = Open(home); err != nil {
			t.Fatal(err)
		}
	}
	defer st.Close()
	if err := st.SetCloudRate("runs", "aws", start.Add(2*time.Hour), 0); err != nil {
		t.Fatal(err)
	}
	spans, err := st.ListCloudSpend(start)
	if err != nil || len(spans) != 2 {
		t.Fatalf("spans = %+v %v", spans, err)
	}
	for _, s := range spans {
		if want := map[string]time.Duration{"gone": time.Hour, "runs": 2 * time.Hour}[s.NodeID]; !s.Start.Equal(start) || s.End.Sub(s.Start) != want {
			t.Errorf("%s: %s to %s, want %s", s.NodeID, s.Start, s.End, want)
		}
	}
}
