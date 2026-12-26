//go:build !js

package store

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSwarmEventsAreFilteredPagedAndBounded(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for i := range swarmEventsKept + 10 {
		swarm := "a"
		if i%2 == 1 {
			swarm = "b"
		}
		if err := st.AddSwarmEvent(protocol.SwarmEvent{SwarmID: swarm, CallerSessionID: "lead-" + swarm, Kind: protocol.SwarmTaskQueued, Title: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(req protocol.SwarmEventsRequest) []protocol.SwarmEvent {
		t.Helper()
		out, err := st.ListSwarmEvents(req)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	got := list(protocol.SwarmEventsRequest{SwarmID: "a", Limit: 2})
	if len(got) != 2 || got[0].Title != fmt.Sprint(swarmEventsKept+8) || got[1].Title != fmt.Sprint(swarmEventsKept+6) {
		t.Fatalf("newest of a: %+v", got)
	}
	if next := list(protocol.SwarmEventsRequest{CallerSessionID: "lead-a", Before: got[1].ID, Limit: 1}); len(next) != 1 || next[0].Title != fmt.Sprint(swarmEventsKept+4) {
		t.Fatalf("next page: %+v", next)
	}
	if n := len(list(protocol.SwarmEventsRequest{})); n != swarmEventsPage {
		t.Fatalf("%d entries without a limit", n)
	}
	if oldest := list(protocol.SwarmEventsRequest{Before: 12, Limit: 5}); len(oldest) != 1 || oldest[0].ID != 11 {
		t.Fatalf("oldest kept: %+v", oldest)
	}
}
