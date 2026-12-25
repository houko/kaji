package workspace

import "testing"

func TestHeldTurns(t *testing.T) {
	for _, tc := range []struct {
		name string
		held heldTurns
		// The finished turn before the reader left the end, the one that ran then (or ended just before), and the next.
		before, latest, next bool
	}{
		{"nothing held", heldTurns{}, false, false, false},
		{"left while a turn ran", heldTurns{session: "a", last: 15, running: true}, false, true, true},
		{"left between turns", heldTurns{session: "a", last: 18}, false, false, true},
		{"another session's", heldTurns{session: "b", last: 1, running: true}, false, false, false},
	} {
		if got := [3]bool{tc.held.holds("a", 1, 8), tc.held.holds("a", 11, 18), tc.held.holds("a", 21, 28)}; got != [3]bool{tc.before, tc.latest, tc.next} {
			t.Errorf("%s: holds %v, want %v", tc.name, got, [3]bool{tc.before, tc.latest, tc.next})
		}
	}
	// A finished turn that gets a late row does not unfold again.
	if (heldTurns{session: "a", last: 18}).holds("a", 11, 19) {
		t.Error("a turn that ended before the reader left the end unfolds")
	}
}
