package state

import "testing"

func TestShipNext(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*GitState, *PRState)
		want ShipStep
	}{
		"uncommitted commits and pushes": {func(g *GitState, _ *PRState) { g.Dirty = true }, ShipStep{Kind: ShipCommitPush}},
		"diverged rebases":               {func(g *GitState, _ *PRState) { g.Ahead, g.Behind = 1, 1 }, ShipStep{Kind: ShipRebase}},
		"pushed opens a change request":  {func(*GitState, *PRState) {}, ShipStep{Kind: ShipCreatePR}},
		"green merges":                   {func(_ *GitState, pr *PRState) { pr.State = "open"; pr.ChecksPassed = 2 }, ShipStep{Kind: ShipMerge, Confirm: true}},
		"red gets fixed":                 {func(_ *GitState, pr *PRState) { pr.State = "open"; pr.ChecksFailed = 1 }, ShipStep{Kind: ShipFixChecks}},
	} {
		t.Run(name, func(t *testing.T) {
			g, pr := feature(), PRState{}
			c.edit(&g, &pr)
			if got := shipNext(g, pr); got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
