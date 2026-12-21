//go:build !js

package usage

import (
	"encoding/json"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/msp"
)

func TestMuseObservation(t *testing.T) {
	var u msp.Usage
	_ = json.Unmarshal([]byte(`{"usage":{"observedAtMs":1800000000000,"tier":"Pro","window":{"resetsAtMs":1800003600000,"usedPercent":33,"windowDurationMins":300},"weekly":{"resetsAtMs":1800300000000,"usedPercent":12}}}`), &u)
	obs, ok := MuseObservation(u)
	if !ok || obs.Plan != "Pro" || len(obs.Windows) != 2 {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	if w := obs.Windows[0]; w.ID != "five_hour" || w.UsedPercent != 33 || w.ResetAt != "2027-01-15T09:00:00Z" || w.DurationSeconds != 18000 {
		t.Fatalf("unexpected current window: %+v", w)
	}
	if w := obs.Windows[1]; w.ID != "weekly" || w.UsedPercent != 12 {
		t.Fatalf("unexpected weekly window: %+v", w)
	}
	if _, ok := MuseObservation(msp.Usage{}); ok {
		t.Fatal("no usage must not observe")
	}
}

func TestParseAntigravityUsage(t *testing.T) {
	out := []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
		{"name":"Gemini models","buckets":[
			{"id":"g5","name":"5h Limit Remaining","window":"5h","remaining_fraction":0.75,"reset_time":"2027-01-01T05:00:00Z"},
			{"id":"gw","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.4,"reset_time":"1970-01-01T00:00:00Z"}]},
		{"name":"Claude models","buckets":[
			{"id":"cw","name":"Weekly Limit Remaining","window":"weekly","disabled":true},
			{"id":"skip","name":"x","window":"weekly"}]}]}}}`)
	windows, err := parseAntigravityUsage(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 3 {
		t.Fatalf("want 3 windows, got %+v", windows)
	}
	if w := windows[0]; w.Label != "Gemini · 5h" || w.ShortLabel != "Gemini 5h" || w.UsedPercent != 25 || w.DurationSeconds != 18000 || w.ResetAt == "" || w.Summary {
		t.Fatalf("unexpected 5h window: %+v", w)
	}
	if w := windows[1]; w.Label != "Gemini · Weekly" || !w.Summary || w.ResetAt != "" || w.UsedPercent < 59.9 || w.UsedPercent > 60.1 {
		t.Fatalf("unexpected weekly window (an epoch reset means unused): %+v", w)
	}
	if w := windows[2]; w.Label != "Claude · Weekly · Disabled" || w.Summary || w.UsedPercent != 0 {
		t.Fatalf("unexpected disabled window: %+v", w)
	}
	if _, err := parseAntigravityUsage([]byte(`{"status":"ERROR","error":"Set GEMINI_API_KEY"}`)); err != errAntigravityAPIKey {
		t.Fatalf("api key sign-in must report no quota, got %v", err)
	}
}

// The configured executable is read on every probe, so a provider binary path changed in settings applies without restarting the daemon.
func TestBinaryLookupFollowsConfig(t *testing.T) {
	s := NewService(nil)
	if got := s.binary("muse"); got != "muse" {
		t.Fatalf("without a lookup: want PATH name, got %q", got)
	}
	path := ""
	s.SetBinaryLookup(func(name string) string {
		if name == "muse" {
			return path
		}
		return ""
	})
	if got := s.binary("muse"); got != "muse" {
		t.Fatalf("empty configured path: want PATH name, got %q", got)
	}
	path = "/opt/muse/bin/muse"
	if got := s.binary("muse"); got != path {
		t.Fatalf("changed configured path: want %q, got %q", path, got)
	}
	if got := s.binary("agy"); got != "agy" {
		t.Fatalf("unconfigured CLI: want PATH name, got %q", got)
	}
}
