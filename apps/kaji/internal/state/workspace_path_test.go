//go:build !js

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A diff names files from the repository root, and the daemon's file operations take them from the workspace, which can be a folder below it.
func TestWorkspacePath(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws", Cwd: "/repo/sub/app"}})
	s.SelectedWorkspaceID.Set("ws")
	for _, c := range []struct {
		status     *protocol.CheckoutStatus
		file, want string
	}{
		{nil, "sub/app/a.txt", "sub/app/a.txt"},
		{&protocol.CheckoutStatus{Cwd: "/repo/sub/app", Dir: "sub/app"}, "sub/app/a.txt", "a.txt"},
		{&protocol.CheckoutStatus{Cwd: "/repo/sub/app", Dir: "sub/app"}, "un.txt", "../../un.txt"},
		{&protocol.CheckoutStatus{Cwd: "/repo/sub/app"}, "a.txt", "a.txt"},
		{&protocol.CheckoutStatus{Cwd: "/other/sub", Dir: "sub"}, "sub/a.txt", "sub/a.txt"},
	} {
		s.CheckoutStatus.Set(c.status)
		app.Settle()
		if got := s.WorkspacePath(c.file); got != c.want {
			t.Errorf("%s with %+v = %s, want %s", c.file, c.status, got, c.want)
		}
	}
}
