package protocol

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestParseHostLabels(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want map[string]string
		bad  bool
	}{
		{in: ""},
		{in: " , "},
		{in: "gpu=yes, zone = home,", want: map[string]string{"gpu": "yes", "zone": "home"}},
		{in: "xcode=", want: map[string]string{"xcode": ""}},
		{in: "gpu=yes,gpu=yes", want: map[string]string{"gpu": "yes"}},
		{in: "gpu=yes,gpu=no", bad: true},
		{in: "gpu", bad: true},
		{in: "=yes", bad: true},
		{in: "a=b=c", bad: true},
		{in: "a b=c", bad: true},
	} {
		got, err := ParseHostLabels(tc.in)
		if tc.bad {
			if err == nil {
				t.Errorf("%q gave %v", tc.in, got)
			}
			continue
		}
		if err != nil || !maps.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
			t.Errorf("%q gave %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	if got := FormatHostLabels(map[string]string{"zone": "home", "gpu": "yes", "xcode": ""}); got != "gpu=yes,xcode=,zone=home" {
		t.Errorf("formatted %q", got)
	}
}

func TestParseHostTaints(t *testing.T) {
	if got, err := ParseHostTaints("ci, team=web,ci,"); err != nil || !slices.Equal(got, []string{"ci", "team=web"}) {
		t.Errorf("%v, %v", got, err)
	}
	if got, err := ParseHostTaints(" "); err != nil || got != nil {
		t.Errorf("an empty list gave %v, %v", got, err)
	}
	for _, bad := range []string{"=x", "a=b=c", "two words", "*"} {
		if got, err := ParseHostTaints(bad); err == nil {
			t.Errorf("%q gave %v", bad, got)
		}
	}
}

// A daemon tells a client that clears the labels from one that does not know them by whether they are sent.
func TestEmptyLabelsAndTaintsAreSent(t *testing.T) {
	raw, err := json.Marshal(PlacementConfig{})
	if err != nil || !strings.Contains(string(raw), `"labels":null`) || !strings.Contains(string(raw), `"taints":null`) {
		t.Errorf("%s, %v", raw, err)
	}
}

func TestPlacementCapacityCountsWhatFitsNow(t *testing.T) {
	load := func(running, slots int) *HostLoad {
		return &HostLoad{Running: running, Reserved: 1, Slots: &slots, Caps: PlacementConfig{MaxSessions: 8}}
	}
	running, slots, limit := PlacementCapacity([]PlacementHost{{Load: load(2, 3)}, {Load: load(0, 5), Reason: PlacementOffline}, {}})
	if running != 4 || slots != 3 || limit != 16 {
		t.Fatalf("capacity = %d running, %d slots, %d at most", running, slots, limit)
	}
}

func TestPlacementReasonTextHasTheNumbers(t *testing.T) {
	cpu, free := 85.0, uint64(3)<<30
	load := &HostLoad{CPUPercent: &cpu, DiskFree: &free, Caps: PlacementConfig{MaxSessions: 8, MaxCPUPercent: 80, MinFreeDiskGB: 5}}
	for reason, want := range map[string]string{
		PlacementCPU: "80", PlacementDisk: "3 GB of disk space is free, and 5 GB", PlacementSessions: "8 sessions", PlacementNoAgents: "sign in", PlacementNoAnswer: "did not answer",
	} {
		if got := PlacementReasonText(reason, load, HostRules{}); !strings.Contains(got, want) {
			t.Errorf("%s = %q, want %q in it", reason, got, want)
		}
		if got := PlacementReasonText(reason, nil, HostRules{}); got == "" {
			t.Errorf("%s has no words without a load", reason)
		}
	}
}
