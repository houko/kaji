package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFileReferenceKeepsItsLine(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Cwd: "/work/app"}})
		s.SelectedWorkspaceID.Set("w")
		s.OpenFiles.Set([]OpenFileTab{{Path: "pkg/a.go", Content: "a\nb\nc\n"}})
		s.OpenFileLink("/work/app/pkg/a.go:2")
		if got := s.OpenFilePath.GetUntracked(); got != "pkg/a.go" {
			t.Errorf("opened %q, want pkg/a.go", got)
		}
		if got := s.EditorReveal.GetUntracked(); got.Path != "pkg/a.go" || got.Line != 2 {
			t.Errorf("reveals %+v, want line 2 of pkg/a.go", got)
		}
		s.OpenFileLink("pkg/a.go:2:1-3")
		if got, want := s.EditorReveal.GetUntracked(), (EditorReveal{Path: "pkg/a.go", Line: 2, EndLine: 3}); got != want {
			t.Errorf("a range reveals %+v, want %+v", got, want)
		}
		s.OpenFileLink("pkg/a.go")
		if got := s.EditorReveal.GetUntracked(); got != (EditorReveal{}) {
			t.Errorf("a path without a line reveals %+v", got)
		}
		return core.View{}
	})
}

// A document opens as its preview, which has no lines: a reference to one shows the source, until the file is opened again or the view is chosen.
func TestFileReferenceShowsTheSource(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Cwd: "/work/app"}})
		s.SelectedWorkspaceID.Set("w")
		s.OpenFiles.Set([]OpenFileTab{{Path: "plan.md", Content: "# Plan\n"}, {Path: "README.md"}, {Path: "orders.csv", Content: "a,b\n1,2\n"}})
		view := func(want string) {
			t.Helper()
			if got := s.FileViewer("plan.md", ""); got != want {
				t.Errorf("shows the %s, want the %s", got, want)
			}
		}
		view(FileViewerPreview)
		s.OpenFileLink("plan.md:1")
		view(FileViewerSource)
		if got := s.FileViewer("README.md", ""); got != FileViewerPreview {
			t.Errorf("another document shows its %s", got)
		}
		s.OpenFileLink("plan.md")
		view(FileViewerPreview)
		s.OpenFileAt("plan.md", 1, 0, 2)
		view(FileViewerSource)
		s.SetFileViewer("plan.md", FileViewerPreview)
		view(FileViewerPreview)
		// A table selects the cell at the place, so it stays one.
		s.OpenFileAt("orders.csv", 2, 2, 1)
		if got := s.FileViewer("orders.csv", ""); got != FileViewerPreview {
			t.Errorf("a table shows its %s", got)
		}
		return core.View{}
	})
}

// Word documents and presentations open as their pages and workbooks in the editor, until another view is chosen for the format.
func TestOfficeDocumentsRememberTheirViewer(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		for path, want := range map[string]string{"a.docx": FileViewerPreview, "a.pptx": FileViewerPreview, "a.xlsx": FileViewerSource} {
			if got := s.FileViewer(path, protocol.FileKindBinary); got != want {
				t.Errorf("%s opens as %s, want %s", path, got, want)
			}
		}
		s.SetFileViewer("a.docx", FileViewerSource)
		s.SetFileViewer("a.xlsx", FileViewerPreview)
		if s.FileViewer("b.docx", protocol.FileKindBinary) != FileViewerSource || s.FileViewer("b.xlsx", protocol.FileKindBinary) != FileViewerPreview {
			t.Error("the chosen viewer is not kept for the format")
		}
		return core.View{}
	})
}
