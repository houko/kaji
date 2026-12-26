//go:build !js

package session

import (
	"fmt"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A conversation that grows while it is read shows every entry once.
func TestTimelineViewOfAGrowingConversationHasNoDuplicates(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	add := func(i int) error {
		_, err := mgr.store.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("entry %d", i)})
		return err
	}
	for i := range 1500 {
		if err := add(i); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	done := make(chan struct{})
	wg.Go(func() {
		defer close(done)
		for i := range 1500 {
			if err := add(1500 + i); err != nil {
				t.Error(err)
				return
			}
		}
	})
	check := func() {
		entries, err := mgr.scanEntries(ag.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := 1; i < len(entries); i++ {
			if entries[i].seq <= entries[i-1].seq {
				t.Fatalf("entry #%d follows #%d", entries[i].seq, entries[i-1].seq)
			}
		}
	}
	for growing := true; growing; {
		select {
		case <-done:
			growing = false
		default:
		}
		check()
		check()
		if growing {
			mgr.invalidateTimelineView(ag.ID)
		}
	}
}
