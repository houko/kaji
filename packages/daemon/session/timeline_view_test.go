//go:build !js

package session

import (
	"fmt"
	"strings"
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

// A row that changes while the conversation is read must not stay behind in the cache with its old text.
func TestTimelineViewShowsARowChangedWhileItWasBuilt(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 1500 {
		if _, err := mgr.store.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("entry %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	rows, _, _, err := mgr.store.FetchTimeline(ag.ID, 0, 1, false)
	if err != nil || len(rows) != 1 {
		t.Fatalf("first row = %v, %v", rows, err)
	}
	row := rows[0]
	for i := range 200 {
		mgr.invalidateTimelineView(ag.ID)
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := mgr.scanEntries(ag.ID, nil); err != nil {
				t.Error(err)
			}
		})
		row.Item.Text = fmt.Sprintf("changed %d", i)
		err := mgr.store.UpdateTimelineRow(row)
		mgr.invalidateTimelineView(ag.ID)
		wg.Wait()
		if err != nil {
			t.Fatal(err)
		}
		entries, err := mgr.scanEntries(ag.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := mgr.entryLines(ag.ID, entries, []int{0})
		if err != nil {
			t.Fatal(err)
		}
		if got := lines[row.Sequence]; !strings.Contains(got, row.Item.Text) {
			t.Fatalf("the cache kept %q after the row became %q", got, row.Item.Text)
		}
	}
}
