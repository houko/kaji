package hostview

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadings(t *testing.T) {
	level := func(r Reading) string {
		if r.Share() < 0 && r.Level() == Fine {
			return "none"
		}
		return map[Level]string{Fine: "fine", High: "warn", Critical: "danger"}[r.Level()]
	}
	cpu := func(v ...float64) Reading { return CPU(state.Node{CPU: v}) }
	memory := func(v ...float64) Reading { return Memory(state.Node{Memory: v}) }
	load := func(cores int, v ...float64) Reading {
		return Load(state.Node{Load: v, Machine: &protocol.MachineStatus{Cores: cores}})
	}
	for _, tc := range []struct {
		name    string
		reading Reading
		want    string
	}{
		{"no CPU reading", cpu(), "none"},
		{"idle CPU", cpu(0), "fine"},
		{"CPU below the warning", cpu(74.9), "fine"},
		{"CPU at the warning", cpu(75), "warn"},
		{"CPU at the danger", cpu(90), "danger"},
		{"the last CPU reading counts", cpu(99, 10), "fine"},
		{"no memory reading", memory(), "none"},
		{"memory below the warning", memory(84.9), "fine"},
		{"memory at the warning", memory(85), "warn"},
		{"memory at the danger", memory(95), "danger"},
		{"no load reading", load(8), "none"},
		{"load below one per core", load(8, 7.9), "fine"},
		{"load of one per core", load(8, 8), "warn"},
		{"load of one and a half per core", load(8, 12), "danger"},
		{"load with an unknown number of cores", load(0, 1), "warn"},
		{"load without a machine", Load(state.Node{Load: []float64{.5}}), "fine"},
	} {
		if got := level(tc.reading); got != tc.want {
			t.Errorf("%s: %s (share %v), want %s", tc.name, got, tc.reading.Share(), tc.want)
		}
	}
	if got := load(8, 4).Share(); got != .5 {
		t.Errorf("share = %v, want half of the cores", got)
	}
}
