//go:build !js

package workspace

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/explorer"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestExplorerRenameKeepsToItsWorkspace has the user open another workspace, where files of both names are open, before the host answers a rename. The answer must not turn the one on screen into the other.
func TestExplorerRenameKeepsToItsWorkspace(t *testing.T) {
	s, host := startLive(t, nil, func(_ *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{explorer.View{App: app, FullWidth: true}, ui.Toasts{Toaster: app.Toasts}}}
	})
	host.answer(protocol.MsgFileListReq, []protocol.FileEntry{{Name: "a.go", Path: "a.go"}})
	host.answer(protocol.MsgFileRenameReq, map[string]bool{"renamed": true})
	s.Post(func() {
		s.state.Workspaces.Set(append(slices.Clone(s.state.Workspaces.GetUntracked()), protocol.Workspace{ID: "w2", Title: "Another branch", Cwd: "/other"}))
		s.state.WorkspaceFiles.Set([]protocol.FileEntry{{Name: "a.go", Path: "a.go"}})
	})
	s.WaitFor("id:explorer-menu-a.go", 5*time.Second)
	s.Press("id:explorer-menu-a.go")
	s.WaitFor("id:explorer-rename-a.go", 3*time.Second)
	s.Press("id:explorer-rename-a.go")
	s.WaitFor("id:explorer-rename-input", 3*time.Second)
	s.Clear("id:explorer-rename-input")
	s.Type("id:explorer-rename-input", "b.go")

	// The host cannot answer while its lock is held.
	host.mu.Lock()
	s.Press("id:explorer-rename-bar >> label:Save")
	s.Post(func() {
		s.state.SelectedWorkspaceID.Set("w2")
		s.state.OpenFiles.Set([]state.OpenFileTab{{Path: "a.go"}, {Path: "b.go"}})
		s.state.OpenFilePath.Set("a.go")
	})
	s.Settle()
	host.mu.Unlock()

	s.WaitFor("text:Renamed to b.go", 5*time.Second)
	s.Settle()
	if at := s.state.OpenFilePath.GetUntracked(); at != "a.go" {
		t.Fatalf("the other workspace turned to %s", at)
	}
}
