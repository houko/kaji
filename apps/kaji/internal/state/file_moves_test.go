//go:build !js

package state

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCanMoveFile(t *testing.T) {
	for _, c := range []struct {
		rel, dir string
		want     bool
	}{
		{"a.txt", "docs", true},
		{"docs/a.txt", "", true},
		{"docs/a.txt", "docs", false},
		{"a.txt", "", false},
		{"docs", "docs", false},
		{"docs", "docs/guide", false},
		{"docs", "docs-old", true},
		{"", "docs", false},
	} {
		if got := CanMoveFile(c.rel, c.dir); got != c.want {
			t.Errorf("%q into %q: %v", c.rel, c.dir, got)
		}
	}
}

// TestFollowMovedFolder moves a folder with an open file that has unsaved text, next to one whose name only starts the same and one that shows a file which was at the new path before.
func TestFollowMovedFolder(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.OpenFiles = core.NewSignalFunc(s.Scope, []OpenFileTab{
		{Path: "docs/a.md", Content: "typed", Original: "read", SubscriptionID: "one", DiskState: DiskDeleted},
		{Path: "docs-old/a.md", SubscriptionID: "two"},
		{Path: "src/docs/a.md", Content: "gone"},
	}, nil)
	s.OpenFilePath = core.NewSignal(s.Scope, "docs/a.md")
	s.FollowMovedFile("docs", "src/docs")
	tabs := s.OpenFiles.GetUntracked()
	if len(tabs) != 2 || tabs[0].Path != "src/docs/a.md" || tabs[0].Content != "typed" || tabs[0].DiskState != "" || tabs[1].Path != "docs-old/a.md" || tabs[1].SubscriptionID != "two" {
		t.Fatalf("tabs: %+v", tabs)
	}
	if at := s.OpenFilePath.GetUntracked(); at != "src/docs/a.md" {
		t.Fatalf("shows %s", at)
	}
}

func TestOwnFiles(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.opts.DaemonURL = "ws://127.0.0.1:1"
	root := t.TempDir()
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: root}})
	in, out := fileURL(filepath.Join(root, "docs", "a b.md")), fileURL(filepath.Join(t.TempDir(), "c.md"))
	if got := s.OwnFiles([]string{in}); !slices.Equal(got, []string{"docs/a b.md"}) {
		t.Fatalf("own: %q", got)
	}
	for _, uris := range [][]string{{in, out}, {fileURL(root)}, {fileURL(root + "-other/a.md")}} {
		if got := s.OwnFiles(uris); got != nil {
			t.Errorf("%q are own: %q", uris, got)
		}
	}
	s.ActiveHostID.Set("studio")
	if got := s.OwnFiles([]string{in}); got != nil {
		t.Errorf("own files on another computer: %q", got)
	}
}
