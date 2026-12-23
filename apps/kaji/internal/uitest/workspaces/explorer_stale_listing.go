//go:build !js

package workspaces

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ExplorerKeepsEntriesOverStaleFileList covers a workspace refresh that finishes after a newer listing: its file list was read before a folder was created, and the tree must keep the folder rather than drop it, and the folder's open menu with it, until the next refresh.
func ExplorerKeepsEntriesOverStaleFileList(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	ui.WaitFor("id:welcome-start-demo", 3*time.Second)
	ui.Press("id:welcome-start-demo")
	ui.WaitFor("id:workspace-surface", fixture.DemoStart)
	ui.WaitFor("id:explorer-file-main.go", 5*time.Second)
	// The file list as a refresh reads it before the folder exists.
	var listed atomic.Pointer[[]protocol.FileEntry]
	ui.WaitUntil(5*time.Second, func() bool {
		ui.Post(func() {
			files := app.WorkspaceFiles.GetUntracked()
			listed.Store(&files)
		})
		p := listed.Load()
		return p != nil && len(*p) > 0
	})
	stale := *listed.Load()

	ui.Press("id:btn-explorer-new-folder")
	ui.WaitFor("id:explorer-create-bar", 3*time.Second)
	ui.Type("id:explorer-new-file-input", "docs")
	ui.Press("id:explorer-create-submit")
	ui.WaitFor("id:explorer-file-docs", 5*time.Second)

	// A refresh that read the files before the folder existed lands last.
	ui.Post(func() { app.WorkspaceFiles.Set(append([]protocol.FileEntry(nil), stale...)) })
	ui.Settle()
	if !ui.Exists("id:explorer-file-docs") {
		t.Fatal("a stale workspace file list dropped the new folder from the tree")
	}
	ui.Press("id:explorer-menu-docs")
	ui.WaitFor("id:explorer-new-file-in-docs", 3*time.Second)
}
