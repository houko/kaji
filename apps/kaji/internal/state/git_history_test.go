package state

import (
	"strconv"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestJoinHistory(t *testing.T) {
	// commits are those named from down to to, newest first.
	commits := func(from, to int) []protocol.GitCommit {
		var out []protocol.GitCommit
		for i := from; i > to; i-- {
			out = append(out, protocol.GitCommit{Hash: strconv.Itoa(i)})
		}
		return out
	}
	rewritten := commits(200, 150)
	rewritten[10].Hash = "amended"
	for _, tc := range []struct {
		name         string
		loaded, page []protocol.GitCommit
		want         int
	}{
		{"nothing loaded", nil, commits(200, 150), 50},
		{"only the first page loaded", commits(200, 150), commits(203, 153), 50},
		{"nothing new", commits(200, 80), commits(200, 150), 120},
		{"three new commits", commits(200, 80), commits(203, 153), 123},
		{"a whole page of new commits", commits(200, 80), commits(250, 200), 50},
		{"a rewritten commit", commits(200, 80), rewritten, 50},
		{"commits taken back", commits(200, 80), commits(198, 148), 50},
		{"a history shorter than a page", commits(200, 80), commits(200, 190), 10},
	} {
		got := joinHistory(tc.loaded, tc.page)
		if len(got) != tc.want {
			t.Errorf("%s: %d commits, want %d", tc.name, len(got), tc.want)
		}
		if tc.name != "a rewritten commit" {
			for i := 1; i < len(got); i++ {
				above, _ := strconv.Atoi(got[i-1].Hash)
				if below, _ := strconv.Atoi(got[i].Hash); below != above-1 {
					t.Errorf("%s: %d follows %d", tc.name, below, above)
				}
			}
		}
	}
}
