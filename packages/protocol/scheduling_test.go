package protocol

import (
	"math"
	"testing"
)

func TestHostRulesMismatch(t *testing.T) {
	labels := map[string]string{"os": "linux", "gpu": "yes"}
	for _, tc := range []struct {
		name           string
		rules          HostRules
		taints         []string
		reason, detail string
	}{
		{name: "nothing asked"},
		{name: "matching labels", rules: HostRules{NodeSelector: map[string]string{"os": "linux", "gpu": "yes"}}},
		{name: "other value", rules: HostRules{NodeSelector: map[string]string{"os": "darwin"}}, reason: PlacementLabels, detail: "os=darwin"},
		{name: "label missing", rules: HostRules{NodeSelector: map[string]string{"xcode": ""}}, reason: PlacementLabels, detail: "xcode="},
		{name: "taint", taints: []string{"ci"}, reason: PlacementTaint, detail: "ci"},
		{name: "tolerated by key", rules: HostRules{Tolerations: []string{"team"}}, taints: []string{"team=web"}},
		{name: "tolerated exactly", rules: HostRules{Tolerations: []string{"team=web"}}, taints: []string{"team=web"}},
		{name: "other value tolerated", rules: HostRules{Tolerations: []string{"team=db"}}, taints: []string{"team=web"}, reason: PlacementTaint, detail: "team=web"},
		{name: "one of two tolerated", rules: HostRules{Tolerations: []string{"ci"}}, taints: []string{"ci", "slow"}, reason: PlacementTaint, detail: "slow"},
		{name: "all tolerated", rules: HostRules{Tolerations: []string{"*"}}, taints: []string{"ci", "slow"}},
	} {
		if reason, detail := tc.rules.Mismatch(labels, tc.taints); reason != tc.reason || detail != tc.detail {
			t.Errorf("%s: %q %q, want %q %q", tc.name, reason, detail, tc.reason, tc.detail)
		}
	}
}

func TestSchedulingInputIsChecked(t *testing.T) {
	for _, r := range []HostRules{{NodeSelector: map[string]string{"": "x"}}, {NodeSelector: map[string]string{"a b": "x"}}, {NodeSelector: map[string]string{"a": "x,y"}}, {Tolerations: []string{"=x"}}, {Tolerations: []string{"a=b=c"}}} {
		if r.Validate() == nil {
			t.Errorf("%+v passed", r)
		}
	}
	if err := (HostRules{NodeSelector: map[string]string{"kaji.dev/zone": "home"}, Tolerations: []string{"*", "ci", "team=web"}}).Validate(); err != nil {
		t.Error(err)
	}
	for _, r := range []WorkRequests{{CPU: -1}, {CPU: math.NaN()}, {CPU: 2000}, {MemoryGB: 4096}} {
		if r.Validate() == nil {
			t.Errorf("%+v passed", r)
		}
	}
	if err := (WorkRequests{CPU: .5, MemoryGB: 8}).Validate(); err != nil {
		t.Error(err)
	}
}
