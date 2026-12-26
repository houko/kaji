//go:build !js

package workspace

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/explorer"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestExplorerKeepsUnreadFoldersOpen opens a folder and has the host refuse to read it again: it stays open with what it showed and says so, until it is read on request, the host is back, or the folder above it no longer has it.
func TestExplorerKeepsUnreadFoldersOpen(t *testing.T) {
	s, host := startLive(t, nil, func(_ *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{explorer.View{App: app, FullWidth: true}}}
	})
	folder := func(name string) protocol.FileEntry { return protocol.FileEntry{Name: name, Path: name, IsDir: true} }
	var mu sync.Mutex
	lists := map[string][]protocol.FileEntry{"": {folder("docs"), folder("src")}, "docs": {{Name: "a.md", Path: "docs/a.md"}}, "src": {{Name: "b.go", Path: "src/b.go"}}}
	has := func(dir string, list []protocol.FileEntry) {
		mu.Lock()
		defer mu.Unlock()
		lists[dir] = list
	}
	host.answer(protocol.MsgFileListReq, func(data json.RawMessage) any {
		var req struct{ Path string }
		_ = json.Unmarshal(data, &req)
		mu.Lock()
		defer mu.Unlock()
		if list := lists[req.Path]; list != nil {
			return list
		}
		return nil
	})
	refresh := func() {
		s.Post(func() { s.state.WorkspaceFiles.Set([]protocol.FileEntry{folder("docs"), folder("src")}) })
	}
	online := func(status string) {
		s.Post(func() {
			*s.conn = status
			s.state.ConnStatus.Set(status)
		})
	}
	const unread = "id:explorer-unread"

	refresh()
	s.WaitFor("id:explorer-file-docs", 5*time.Second)
	s.Press("id:explorer-file-docs")
	s.Press("id:explorer-file-src")
	s.WaitFor("id:explorer-file-a.md", 5*time.Second)
	s.WaitFor("id:explorer-file-b.go", 5*time.Second)

	docs := lists["docs"]
	has("docs", nil)
	refresh()
	s.WaitFor(unread, 5*time.Second)
	if !s.Exists("id:explorer-file-a.md") {
		t.Fatal("the folder lost what it showed")
	}
	has("docs", docs)
	s.Press(unread)
	s.WaitForGone(unread, 5*time.Second)

	has("docs", nil)
	refresh()
	s.WaitFor(unread, 5*time.Second)
	online("reconnecting")
	s.Settle()
	if s.Exists(unread) || !s.Exists("id:explorer-file-a.md") {
		t.Fatal("a folder with entries should only show them while the host is away")
	}
	has("docs", append(docs, protocol.FileEntry{Name: "c.md", Path: "docs/c.md"}))
	online("connected")
	s.WaitFor("id:explorer-file-c.md", 5*time.Second)
	if s.Exists(unread) {
		t.Fatal("the folder was read once the host was back, and still says it was not")
	}

	has("docs", nil)
	refresh()
	s.WaitFor(unread, 5*time.Second)
	has("", []protocol.FileEntry{folder("src")})
	s.Press(unread)
	s.WaitForGone("id:explorer-file-docs", 5*time.Second)
	s.Settle()
	if s.Exists(unread) || s.Exists("id:explorer-file-a.md") || !s.Exists("id:explorer-file-b.go") {
		t.Fatal("only the deleted folder should go")
	}
}
