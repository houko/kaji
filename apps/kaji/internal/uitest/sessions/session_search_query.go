//go:build !js

package sessions

import (
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// seedSearchHome writes a daemon home holding Claude and Codex sessions with searchable conversations, as an existing install would have them.
func seedSearchHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "search-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = st.SaveProject(protocol.Project{ID: "proj-shop", Name: "Shop", Path: dir})
	must(err)
	_, err = st.SaveWorkspace(protocol.Workspace{ID: "ws-payments", ProjectID: "proj-shop", Title: "Payments", Cwd: dir})
	must(err)
	seed := func(a protocol.SessionSnapshot, items ...protocol.TimelineItem) {
		t.Helper()
		a.WorkspaceID, a.ProjectID, a.Cwd, a.Status = "ws-payments", "proj-shop", dir, protocol.SessionStatusIdle
		_, err := st.SaveSession(a)
		must(err)
		for _, it := range items {
			_, err := st.AppendTimelineRow(a.ID, 0, it)
			must(err)
		}
	}
	seed(protocol.SessionSnapshot{ID: "se-search-title", Title: "Checkout retry policy", Provider: "claude", Model: "claude-opus-5-5"},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Write down when checkout gives up on a declined card."})
	seed(protocol.SessionSnapshot{ID: "se-search-msg", Title: "Payment webhooks", Provider: "claude", Model: "claude-opus-5-5"},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Add a retry with exponential backoff to the webhook sender."},
		protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: dir + "/src/webhooks/sender.ts"}},
		protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "The sender now retries five times, doubling the wait each time."})
	seed(protocol.SessionSnapshot{ID: "se-search-codex", Title: "Retry queue cleanup", Provider: "codex", Model: "gpt-5"},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Drop retry jobs older than a week."})
	return home
}

// SessionSearchQuery covers the chat search query language in the app: field completions, a provider filter over text matches with their match kinds, an inline warning for a value the parser cannot use, and a search by touched file.
func SessionSearchQuery(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: seedSearchHome(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	app.WaitFor("id:ws-row-ws-payments", 5*time.Second)
	app.Key("mod+shift+f")
	app.WaitFor("id:chat-search-dialog", 3*time.Second)

	// 1. A field prefix and ':' offers the fields it starts.
	app.Type("id:chat-search-input", "pro:")
	app.WaitFor("id:chat-search-suggest-provider:", 3*time.Second)
	app.WaitFor("id:chat-search-suggest-project:", 3*time.Second)
	app.Settle()
	app.Screenshot("session-search-query/01-field-suggestions")
	app.Press("id:chat-search-suggest-provider:")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:chat-search-input").Text == "provider:" })

	// 2. provider:claude keeps the Claude sessions only; the title match ranks first and every match names its kind.
	app.Type("id:chat-search-input", "claude retry")
	app.WaitFor("id:chat-search-result-se-search-title-0", 5*time.Second)
	app.WaitFor("id:chat-search-result-se-search-msg-1", 5*time.Second)
	if app.Exists("id:chat-search-dialog >> text:Retry queue cleanup") {
		t.Fatal("provider:claude must leave the Codex session out")
	}
	for _, kind := range []string{"Title", "Message"} {
		if !app.Exists("id:chat-search-dialog >> text:" + kind) {
			t.Fatalf("match kind %s is not shown", kind)
		}
	}
	app.Settle()
	app.Screenshot("session-search-query/02-provider-filter")

	// 3. A value the parser cannot use is named under the input while the rest of the query still searches.
	app.Type("id:chat-search-input", " status:sleeping")
	app.WaitFor("text:status:sleeping is not a valid filter and is ignored", 3*time.Second)
	app.WaitFor("id:chat-search-result-se-search-title-0", 3*time.Second)
	app.Settle()
	app.Screenshot("session-search-query/03-warning")

	// 4. file: finds the sessions that changed a file, by base name too.
	app.Clear("id:chat-search-input")
	app.Type("id:chat-search-input", "file:sender.ts")
	app.WaitFor("id:chat-search-dialog >> text:src/webhooks/sender.ts", 5*time.Second)
	app.WaitFor("id:chat-search-dialog >> text:File", 3*time.Second)
	app.Settle()
	app.Screenshot("session-search-query/04-file-match")

	// Choosing a match opens its session.
	app.Press("id:chat-search-result-se-search-msg-2")
	app.WaitForGone("id:chat-search-dialog", 3*time.Second)
}
