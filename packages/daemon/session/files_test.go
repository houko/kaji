//go:build !js

package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSessionFilesNeedNoRepository(t *testing.T) {
	m, st := newSearchManager(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "plan.md"), []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	la := m.sessions["se-claude"]
	la.mu.Lock()
	la.snap.Cwd = dir
	la.mu.Unlock()
	root := protocol.CleanSearchPath(dir)
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	record := func(after time.Duration, source string, paths ...string) int64 {
		t.Helper()
		row, err := st.AppendTimelineRow("se-claude", 0, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Changed the files"})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.RecordSessionFiles("se-claude", row.Sequence, at.Add(after), paths, source); err != nil {
			t.Fatal(err)
		}
		return row.Sequence
	}
	record(0, protocol.SessionFileSourceTool, root+"/docs/plan.md", root+"/gone.txt")
	record(time.Minute, protocol.SessionFileSourceTool, "/elsewhere/notes.md")
	last := record(2*time.Minute, protocol.SessionFileSourceDiff, "docs/plan.md")

	res, err := m.SessionFiles("se-claude")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]protocol.SessionFile{}
	for _, f := range res.Files {
		if _, twice := got[f.Path]; twice {
			t.Errorf("%s is listed twice", f.Path)
		}
		got[f.Path] = f
	}
	if len(res.Files) == 0 || res.Files[0].Path != "docs/plan.md" || res.Files[0].TurnSeq != last {
		t.Errorf("the file changed last is not first: %+v", res.Files)
	}
	if f, ok := got["gone.txt"]; !ok || !f.Deleted {
		t.Errorf("gone.txt = %+v, want it listed as deleted", f)
	}
	// Of a file outside the session's folder nothing is told: a device that may only read the workspace asks too.
	if f, ok := got["/elsewhere/notes.md"]; !ok || f.Deleted {
		t.Errorf("/elsewhere/notes.md = %+v, want it listed without its state", f)
	}
	if got["docs/plan.md"].Deleted {
		t.Error("docs/plan.md is there but listed as deleted")
	}
	if res.Truncated {
		t.Error("a short list says that it leaves files out")
	}
	if _, err := m.SessionFiles("se-none"); err == nil {
		t.Error("an unknown session has files")
	}
}
