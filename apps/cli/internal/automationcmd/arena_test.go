//go:build !js

package automationcmd

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestArenaFailureAdvisesARerunOnlyWhereItHelps(t *testing.T) {
	left, right := protocol.ArenaLaneFailure{Label: "Left", Error: "no"}, protocol.ArenaLaneFailure{Label: "Right", Error: "gone", Final: true}
	got := arenaFailure([]protocol.ArenaLaneFailure{left, right}, 3, "K").Error()
	for _, want := range []string{"2 of 3", "Right: gone", "--idempotency-key K to start only Left", "cannot start Right"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	if got := arenaFailure([]protocol.ArenaLaneFailure{right}, 2, "K").Error(); strings.Contains(got, "rerun") {
		t.Errorf("%q advises a rerun that cannot help", got)
	}
}
