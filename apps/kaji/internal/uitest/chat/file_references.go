//go:build !js

package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// FileReferences covers the files a reply refers to: one opens in the editor at its line, a document as its source, and one outside the workspace says why it does not. The menu of a reference copies it, and leaves out what a file outside the workspace has no place in.
func FileReferences(t *testing.T) {
	// The menu of a link in a text is the platform's, so the test names one that has it.
	app, d := fixture.StartTestApp(t, 1440, 900, nsgotest.Environment(core.Environment{OS: core.OSMacOS}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	ws, dir := referringConversation(t, fixture.DialTestDaemon(t, d))
	fixture.RevealRow(app, ws)
	app.Press("id:ws-row-" + ws)
	app.WaitFor("id:reply-file-pkg/ferry.go:120-122", 10*time.Second)
	app.Settle()

	app.RightClick("id:reply-file-pkg/ferry.go:120-122")
	app.WaitFor("id:reference-copy-reference", 3*time.Second)
	if app.Exists("id:reply-menu-fork") {
		t.Error("the menu of a reference opens the reply's too")
	}
	app.Screenshot("file-references/menu")
	app.Press("id:reference-copy-reference")
	if app.Clipboard != "pkg/ferry.go:120-122" {
		t.Errorf("the reference copied is %q", app.Clipboard)
	}
	app.RightClick("id:reply-file-pkg/ferry.go:120-122")
	app.WaitFor("id:reference-copy-path", 3*time.Second)
	app.Press("id:reference-copy-path")
	if want := filepath.Join(dir, "pkg", "ferry.go"); app.Clipboard != want {
		t.Errorf("the path copied is %q, want %q", app.Clipboard, want)
	}

	if got := app.DragFilesOut("id:reply-file-pkg/ferry.go:120-122", core.DragCopied); !slices.Equal(got, []string{filepath.Join(dir, "pkg", "ferry.go")}) {
		t.Errorf("dragging a reference carries %q", got)
	}

	app.Press("id:reply-file-pkg/ferry.go:120-122")
	app.WaitFor("id:code-editor", 5*time.Second)
	app.WaitFor("text:/line 120$/", 5*time.Second)
	app.Settle()
	app.Screenshot("file-references/open-at-line")

	back := func() {
		app.Press("id:station-chat")
		app.WaitFor("id:assistant-message", 5*time.Second)
		app.Settle()
	}
	back()
	app.Press("id:assistant-message >> text:the route")
	app.WaitFor("id:editor-tab-route.md", 5*time.Second)
	app.WaitFor("text:/step 60$/", 5*time.Second)
	if app.Exists("id:editor-markdown-preview") {
		t.Error("a line of a document opens its preview, which has no lines")
	}

	back()
	app.RightClick("id:assistant-message >> text:the notes")
	labels := popupLabels(app)
	if want := []string{"Open in editor", "Copy file path", "Copy as reference"}; !slices.Equal(labels, want) {
		t.Errorf("the menu of a file outside the workspace has %q, want %q", labels, want)
	}
	app.ClosePopup()
	app.Press("id:assistant-message >> text:the notes")
	app.WaitFor("text:/outside this workspace's folder/", 5*time.Second)
}

func popupLabels(app *nsgotest.App) []string {
	var out []string
	for _, item := range app.PopupMenu {
		out = append(out, item.Label)
	}
	return out
}

// referringConversation makes a conversation whose reply refers to lines of a file, to a line of a document and to a file outside its folder. It returns its workspace and folder.
func referringConversation(t *testing.T, cl *client.Client) (workspace, dir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "refs-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir = filepath.Join(root, "harbor")
	if err := os.MkdirAll(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	var code, route strings.Builder
	code.WriteString("package pkg\n")
	for i := 2; i <= 200; i++ {
		fmt.Fprintf(&code, "// line %d\n", i)
	}
	for i := 1; i <= 90; i++ {
		fmt.Fprintf(&route, "- step %d\n", i)
	}
	for name, text := range map[string]string{"harbor/pkg/ferry.go": code.String(), "harbor/route.md": route.String(), "notes.md": "private\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prompt := "The ferry leaves late in `pkg/ferry.go:120-122`, as [the route](route.md#L60) says and [the notes](" + root + "/notes.md) do not"
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Ferry times", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Ferry times"}, InitialPrompt: prompt})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	return res.Workspace.ID, dir
}
