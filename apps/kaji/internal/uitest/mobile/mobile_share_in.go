//go:build !js

package mobile

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// startShareInApp starts Kaji in a phone-sized window on daemon d with storage seeded from entries, keeping viewed files for offline reading as a phone build does, and hands back the app state.
func startShareInApp(t *testing.T, d *server.Daemon, entries map[string]string) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true, CacheViewedFiles: true})
		return shell.Root{App: app}
	}, nsgotest.Size(390, 844), fixture.EnglishStorage(entries))
	return ui, app
}

// readApp reads fn on the app's graph goroutine.
func readApp[T any](ui *nsgotest.App, fn func() T) T {
	var got atomic.Pointer[T]
	ui.Post(func() {
		v := fn()
		got.Store(&v)
	})
	ui.WaitUntil(3*time.Second, func() bool { return got.Load() != nil })
	return *got.Load()
}

// waitApp waits until fn, read on the app's graph goroutine, holds.
func waitApp(t *testing.T, ui *nsgotest.App, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	var ok atomic.Bool
	ui.WaitUntil(timeout, func() bool {
		ui.Post(func() {
			if fn() {
				ok.Store(true)
			}
		})
		return ok.Load()
	})
	if !ok.Load() {
		t.Fatalf("timed out waiting for %s", what)
	}
}

// demoScreenshot writes a small PNG standing in for a screenshot shared from another app.
func demoScreenshot(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 96, 64))
	for y := range 64 {
		for x := range 96 {
			img.Set(x, y, color.RGBA{R: uint8(40 + x), G: uint8(90 + y), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "login-crash.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// ShareInVisualAcceptance shares a link, text and a screenshot into Kaji and sends them to an existing session from the share sheet, then loses the host: a file viewed earlier opens from the offline cache with its banner, and a message written meanwhile waits in the outbox with Cancel.
func ShareInVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ui, app := startShareInApp(t, d, nil)
	fixture.StartPhoneDemo(ui)
	ui.WaitFor("id:workspace-surface", fixture.DemoStart)
	ui.WaitFor("text:Analysis for", 5*time.Second)
	session := readApp(ui, func() protocol.SessionSnapshot {
		if a := app.SelectedSession(); a != nil {
			return *a
		}
		return protocol.SessionSnapshot{}
	})
	if session.ID == "" {
		t.Fatal("the demo workspace opened without a session")
	}

	// 1. Another app shares a note, a link and a screenshot: the share sheet opens with them and sends nothing on its own.
	items := []core.SharedItem{
		{Text: "The login page crashes after the latest update", MIME: "text/plain"},
		{Text: "https://example.com/issues/42", MIME: "text/plain"},
		{Path: demoScreenshot(t), Name: "login-crash.png", MIME: "image/png"},
	}
	if nsgotest.Target() == "" {
		ui.ReceiveShare(items...)
	} else {
		// nsgotest's ReceiveShare runs headless and on phone targets only; on a desktop target the share goes to the handler mobile.OnShared calls.
		ui.Post(func() { app.Shares.Receive(items) })
	}
	ui.WaitFor("id:share-target-dialog", 3*time.Second)
	ui.WaitFor("text:login-crash.png", 3*time.Second)
	if got := ui.Find("id:share-text").Text; got != "The login page crashes after the latest update\n\nhttps://example.com/issues/42" {
		t.Fatalf("share text = %q", got)
	}
	ui.Press("id:share-session-" + session.ID)
	ui.Settle()
	ui.Screenshot("mobile-share-in/01-share-sheet")

	// 2. Send: the message reaches the existing session with the screenshot attached, queued behind its turn when it is busy.
	ui.Press("id:share-send")
	ui.WaitForGone("id:share-target-dialog", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	delivered := func() bool {
		ag, err := cl.GetSession(ctx, session.ID)
		if err == nil {
			for _, q := range ag.QueuedMessages {
				if strings.Contains(q.Text, "login page crashes") && len(q.Attachments) == 1 && q.Attachments[0].Name == "login-crash.png" {
					return true
				}
			}
		}
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: session.ID, Direction: protocol.TimelineDirectionTail, Limit: 100})
		if err != nil {
			return false
		}
		for _, r := range page.Rows {
			if r.Item.Type == protocol.TimelineUserMessage && strings.Contains(r.Item.Text, "login page crashes") && len(r.Item.Attachments) == 1 && r.Item.Attachments[0].Name == "login-crash.png" {
				return true
			}
		}
		return false
	}
	ui.WaitUntil(10*time.Second, delivered)
	if !delivered() {
		t.Fatal("the shared message did not reach the session")
	}
	if n := readApp(ui, func() int { return len(app.Outbox.Entries()) }); n != 0 {
		t.Fatalf("%d messages still wait in the outbox", n)
	}
	ui.Settle()
	ui.Screenshot("mobile-share-in/02-sent-to-session")

	// 3. A file opened while connected is kept; once the host is gone it opens from that copy under the offline banner.
	ui.Post(func() { app.OpenFile("main.go") })
	// A file opened from anywhere is a page over the chat.
	ui.WaitFor("id:phone-pane-editor >> id:pane-editor", 5*time.Second)
	ws := readApp(ui, func() string { return app.SelectedWorkspace().Cwd })
	waitApp(t, ui, 5*time.Second, "main.go to be cached", func() bool {
		_, _, _, ok := app.ViewedFiles.Offline("local", ws, "main.go")
		return ok
	})
	ui.Post(func() { app.CloseOpenFile("main.go") })
	d.Close()
	waitApp(t, ui, 10*time.Second, "the host to go away", func() bool { return app.Client() == nil })
	ui.Post(func() { app.OpenFile("main.go") })
	ui.WaitFor("id:editor-offline-banner", 5*time.Second)
	ui.WaitFor(`text:/^Offline copy from \d\d:\d\d$/`, 3*time.Second)
	ui.Settle()
	ui.Screenshot("mobile-share-in/03-offline-file")

	// 4. A message written while the host is away waits in the chat's outbox; Cancel puts it back into the composer.
	ui.Post(func() { app.ActivePane.Set(state.PaneChat) })
	ui.WaitFor("id:session-composer", 3*time.Second)
	ui.Type("id:session-composer", "Run the login tests again after the fix")
	// Return adds a line on phones; the Send button sends.
	ui.Press("id:session-composer >> label:Send")
	ui.WaitFor("id:tray-outbox", 3*time.Second)
	ui.Press("id:tray-outbox")
	ui.WaitFor("id:outbox-drawer", 3*time.Second)
	ui.WaitFor("text:Waiting to send", 3*time.Second)
	ui.WaitFor("id:outbox-drawer >> text:Run the login tests again after the fix", 3*time.Second)
	ui.Settle()
	ui.Screenshot("mobile-share-in/04-outbox-waiting")
	ui.Press("id:outbox-cancel")
	ui.WaitForGone("id:outbox-drawer", 3*time.Second)
	if got := ui.Find("id:session-composer-input").Text; got != "Run the login tests again after the fix" {
		t.Fatalf("composer after cancel = %q", got)
	}
}

// OutboxSendsInOrderOnReconnect starts Kaji with messages left in its outbox by an earlier run, one of which the daemon took before the connection dropped: on connect they go out in order under their own IDs, and the one already taken is not delivered again.
func OutboxSendsInOrderOnReconnect(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	dir, err := os.MkdirTemp("/tmp", "outbox-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Login fixes",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Fix the login flow"},
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	sessionID := res.Session.ID

	// The first message reached the daemon before the earlier run lost its connection, so it is still in that run's outbox.
	first := protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "First: reproduce the crash", ClientMessageID: "cm-outbox-first"}
	if _, err := cl.SendMessage(ctx, first); err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	outbox := map[string][]state.OutboxEntry{"local": {
		{ID: first.ClientMessageID, SessionID: sessionID, Text: first.Text, CreatedAt: created},
		{ID: "cm-outbox-second", SessionID: sessionID, Text: "Second: add a regression test", CreatedAt: created.Add(time.Minute)},
		{ID: "cm-outbox-third", SessionID: sessionID, Text: "Third: open a pull request", CreatedAt: created.Add(2 * time.Minute)},
	}}
	raw, err := json.Marshal(map[string]any{"version": 0, "value": outbox})
	if err != nil {
		t.Fatal(err)
	}
	ui, app := startShareInApp(t, d, map[string]string{"kaji.outbox": string(raw)})

	userRows := func() []string {
		// The queue comes first: a message that leaves it for the timeline between the two reads is then in both, never in neither.
		ag, err := cl.GetSession(ctx, sessionID)
		if err != nil {
			return nil
		}
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, Direction: protocol.TimelineDirectionTail, Limit: 200})
		if err != nil {
			return nil
		}
		var texts []string
		for _, r := range page.Rows {
			if r.Item.Type == protocol.TimelineUserMessage && strings.Contains(r.Item.Text, ": ") {
				texts = append(texts, r.Item.Text)
			}
		}
		for _, q := range ag.QueuedMessages {
			if !slices.Contains(texts, q.Text) {
				texts = append(texts, q.Text)
			}
		}
		return texts
	}
	ui.WaitUntil(20*time.Second, func() bool {
		rows := userRows()
		return len(rows) >= 3 && rows[len(rows)-1] == "Third: open a pull request"
	})
	want := []string{"First: reproduce the crash", "Second: add a regression test", "Third: open a pull request"}
	if got := userRows(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("user messages = %q, want %q", got, want)
	}
	waitApp(t, ui, 5*time.Second, "the outbox to empty", func() bool { return len(app.Outbox.Entries()) == 0 })
}

// ShareSheetWaitsForSwitchedHost picks another host in the share sheet: until that host connects the sheet still holds the last host's sessions and workspaces, so it offers no target and cannot send; back on a connected host the targets return.
func ShareSheetWaitsForSwitchedHost(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ui, app := startShareInApp(t, d, nil)
	fixture.StartPhoneDemo(ui)
	ui.WaitFor("id:workspace-surface", fixture.DemoStart)
	ui.WaitFor("text:Analysis for", 5*time.Second)
	local := readApp(ui, func() string { return app.ActiveHostID.Get() })
	ui.Post(func() {
		app.Hosts.Set(append(append([]state.HostEntry(nil), app.Hosts.Get()...), state.HostEntry{ID: "host-studio", Name: "Studio", URL: "ws://127.0.0.1:1/ws"}))
	})
	items := []core.SharedItem{{Text: "The login page crashes after the latest update", MIME: "text/plain"}}
	if nsgotest.Target() == "" {
		ui.ReceiveShare(items...)
	} else {
		ui.Post(func() { app.Shares.Receive(items) })
	}
	ui.WaitFor("id:share-target-dialog", 3*time.Second)
	ui.WaitFor("id:share-session-search", 3*time.Second)

	ui.Post(func() { app.Shares.SelectHost("host-studio") })
	ui.WaitFor("text:Connecting...", 3*time.Second)
	ui.WaitForGone("id:share-session-search", 3*time.Second)
	if ui.Enabled("id:share-send") {
		t.Fatal("Send is enabled while the sheet lists the last host's sessions")
	}
	ui.Settle()
	ui.Screenshot("mobile-share-in/05-switching-host")

	ui.Post(func() { app.Shares.SelectHost(local) })
	ui.WaitFor("id:share-session-search", 10*time.Second)
	ui.WaitForGone("text:Connecting...", 3*time.Second)
}
