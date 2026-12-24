package store

import (
	"fmt"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Changes made to one workspace at the same time all last, whichever field each of them is about.
func TestUpdateWorkspaceKeepsConcurrentChanges(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.SaveWorkspace(protocol.Workspace{ID: "ws-1", Title: "Harbor"}); err != nil {
		t.Fatal(err)
	}
	const n = 40
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			_, ok, err := s.UpdateWorkspace("ws-1", func(w *protocol.Workspace) bool {
				w.LabelIDs = append(w.LabelIDs, fmt.Sprint(i))
				return true
			})
			if err != nil || !ok {
				t.Errorf("update %d: %v %v", i, ok, err)
			}
		})
	}
	wg.Go(func() {
		_, _, _ = s.UpdateWorkspace("ws-1", func(w *protocol.Workspace) bool { w.Archived = true; return true })
	})
	wg.Wait()
	w, _, err := s.GetWorkspace("ws-1")
	if err != nil || len(w.LabelIDs) != n || !w.Archived || w.Title != "Harbor" {
		t.Fatalf("after %d updates: %d labels, archived %v, title %q, %v", n, len(w.LabelIDs), w.Archived, w.Title, err)
	}
	before := w.Sequence
	if _, ok, err := s.UpdateWorkspace("ws-1", func(*protocol.Workspace) bool { return false }); ok || err != nil {
		t.Fatalf("a refused change was saved: %v %v", ok, err)
	}
	if _, ok, err := s.UpdateWorkspace("missing", func(*protocol.Workspace) bool { return true }); ok || err != nil {
		t.Fatalf("a missing workspace was saved: %v %v", ok, err)
	}
	if w, _, _ := s.GetWorkspace("ws-1"); w.Sequence != before {
		t.Fatalf("a refused change moved the sequence from %d to %d", before, w.Sequence)
	}
}
