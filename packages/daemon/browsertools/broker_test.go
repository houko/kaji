package browsertools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	tabA = "11111111-1111-4111-8111-111111111111"
	tabB = "22222222-2222-4222-8222-222222222222"
)

// fakeHost answers requests the broker sends it with answer, from another goroutine as a real connection would.
type fakeHost struct {
	mu     sync.Mutex
	conn   string
	seen   []protocol.BrowserAutomationRequest
	answer func(req protocol.BrowserAutomationRequest) (protocol.BrowserAutomationResponse, bool)
	broker *Broker
}

func (h *fakeHost) client(kind string, commands ...string) HostClient {
	if len(commands) == 0 {
		commands = protocol.BrowserAutomationCommandNames
	}
	return HostClient{
		ConnectionID:      h.conn,
		HostKind:          kind,
		SupportedCommands: commands,
		Send: func(req protocol.BrowserAutomationRequest) error {
			h.mu.Lock()
			h.seen = append(h.seen, req)
			answer := h.answer
			h.mu.Unlock()
			if answer == nil {
				return nil
			}
			resp, ok := answer(req)
			if ok {
				go h.broker.Receive(resp, h.conn)
			}
			return nil
		},
	}
}

func (h *fakeHost) requests() []protocol.BrowserAutomationRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]protocol.BrowserAutomationRequest(nil), h.seen...)
}

func okFor(req protocol.BrowserAutomationRequest, r protocol.BrowserAutomationResult) (protocol.BrowserAutomationResponse, bool) {
	r.Command = req.Command.Command
	return protocol.BrowserSuccess(req.RequestID, r), true
}

func TestNoHostIsRetryableNoHost(t *testing.T) {
	b := NewBroker(time.Second)
	resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tabA}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrNoHost || !resp.Error.Retryable {
		t.Fatalf("want retryable browser_no_host, got %+v", resp.Error)
	}
}

func TestInvalidRequestsFailWithoutContactingHost(t *testing.T) {
	b := NewBroker(time.Second)
	h := &fakeHost{conn: "c1", broker: b}
	b.Register(h.client("Kaji"))
	cases := []protocol.BrowserAutomationCommand{
		{Command: protocol.BrowserCmdSnapshot, BrowserID: "not-a-tab"},
		{Command: protocol.BrowserCmdClick, BrowserID: tabA, Ref: "e1"},
		{Command: protocol.BrowserCmdNavigate, BrowserID: tabA, URL: "file:///etc/passwd"},
		{Command: protocol.BrowserCmdWait, BrowserID: tabA, Text: "a", URL: "b"},
		{Command: protocol.BrowserCmdWait, BrowserID: tabA},
		{Command: protocol.BrowserCmdLogs, BrowserID: tabA, MaxEntries: 500},
		{Command: protocol.BrowserCmdResize, BrowserID: tabA},
		{Command: "launch_missiles", BrowserID: tabA},
	}
	for _, c := range cases {
		resp := b.Execute(context.Background(), ExecuteInput{Command: c})
		if resp.OK || resp.Error.Code != protocol.BrowserErrUnknown || !strings.HasPrefix(resp.Error.Message, "Browser automation request is invalid") {
			t.Errorf("%+v: want invalid-request failure, got %+v", c, resp.Error)
		}
	}
	if n := len(h.requests()); n != 0 {
		t.Fatalf("host was contacted %d times", n)
	}
}

func TestSingleHostReceivesRequestAndContext(t *testing.T) {
	b := NewBroker(time.Second)
	h := &fakeHost{conn: "c1", broker: b}
	h.answer = func(req protocol.BrowserAutomationRequest) (protocol.BrowserAutomationResponse, bool) {
		return okFor(req, protocol.BrowserAutomationResult{BrowserID: req.Command.BrowserID, Snapshot: "- document"})
	}
	b.Register(h.client("Kaji"))
	resp := b.Execute(context.Background(), ExecuteInput{
		Command:     protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tabA},
		SessionID:   "session-1",
		Cwd:         "/work",
		WorkspaceID: "ws-1",
	})
	if !resp.OK || resp.Result.Snapshot != "- document" {
		t.Fatalf("unexpected response %+v", resp)
	}
	got := h.requests()[0]
	if got.SessionID != "session-1" || got.Cwd != "/work" || got.WorkspaceID != "ws-1" {
		t.Fatalf("request lost caller context: %+v", got)
	}
	if b.PendingCount() != 0 {
		t.Fatal("pending request leaked")
	}
}

func TestNewTabNeedsHostChoiceAndTabsStayWithChosenHost(t *testing.T) {
	b := NewBroker(time.Second)
	h1 := &fakeHost{conn: "c1", broker: b}
	h2 := &fakeHost{conn: "c2", broker: b}
	for _, h := range []*fakeHost{h1, h2} {
		h.answer = func(req protocol.BrowserAutomationRequest) (protocol.BrowserAutomationResponse, bool) {
			id := req.Command.BrowserID
			if req.Command.Command == protocol.BrowserCmdNewTab {
				id = tabB
			}
			return okFor(req, protocol.BrowserAutomationResult{BrowserID: id, URL: "http://localhost:3000"})
		}
	}
	b.Register(h1.client("Kaji"))
	t2, _ := b.Register(h2.client("Kaji"))

	resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrHostAmbiguous || len(resp.Error.BrowserHosts) != 2 {
		t.Fatalf("want ambiguous host failure listing both hosts, got %+v", resp.Error)
	}
	resp = b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab}, BrowserHostID: t2.BrowserHostID})
	if !resp.OK || resp.Result.BrowserHost == nil || resp.Result.BrowserHost.BrowserHostID != t2.BrowserHostID {
		t.Fatalf("new tab should report its host, got %+v", resp)
	}
	resp = b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdReload, BrowserID: tabB}})
	if !resp.OK {
		t.Fatalf("reload failed: %+v", resp.Error)
	}
	if len(h1.requests()) != 0 || len(h2.requests()) != 2 {
		t.Fatalf("tab commands must follow the tab's host: h1=%d h2=%d", len(h1.requests()), len(h2.requests()))
	}
	// An unknown tab with several hosts cannot be routed.
	resp = b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdReload, BrowserID: tabA}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrTabNotFound {
		t.Fatalf("want browser_tab_not_found, got %+v", resp.Error)
	}
}

func TestSoleEligibleHostOpensTabsAndMissingSelectionFails(t *testing.T) {
	b := NewBroker(time.Second)
	viewer := &fakeHost{conn: "c1", broker: b}
	opener := &fakeHost{conn: "c2", broker: b}
	opener.answer = func(req protocol.BrowserAutomationRequest) (protocol.BrowserAutomationResponse, bool) {
		return okFor(req, protocol.BrowserAutomationResult{BrowserID: tabA, URL: "about:blank"})
	}
	b.Register(viewer.client("Viewer", protocol.BrowserCmdListTabs, protocol.BrowserCmdSnapshot))
	b.Register(opener.client("Kaji"))
	if resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab}}); !resp.OK {
		t.Fatalf("sole tab-opening host should be chosen, got %+v", resp.Error)
	}
	resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab}, BrowserHostID: "gone"})
	if resp.OK || resp.Error.Code != protocol.BrowserErrNoHost {
		t.Fatalf("want browser_no_host for an unknown selection, got %+v", resp.Error)
	}
}

func TestListTabsAggregatesHostsAndSeedsAffinity(t *testing.T) {
	b := NewBroker(time.Second)
	h1 := &fakeHost{conn: "c1", broker: b}
	h2 := &fakeHost{conn: "c2", broker: b}
	h1.answer = func(req protocol.BrowserAutomationRequest) (protocol.BrowserAutomationResponse, bool) {
		if req.Command.Command == protocol.BrowserCmdListTabs {
			return okFor(req, protocol.BrowserAutomationResult{Tabs: []protocol.BrowserTabInfo{{BrowserID: tabA, URL: "http://a"}}})
		}
		return okFor(req, protocol.BrowserAutomationResult{BrowserID: req.Command.BrowserID})
	}
	h2.answer = func(req protocol.BrowserAutomationRequest) (protocol.BrowserAutomationResponse, bool) {
		if req.Command.Command == protocol.BrowserCmdListTabs {
			return okFor(req, protocol.BrowserAutomationResult{Tabs: []protocol.BrowserTabInfo{{BrowserID: tabB, URL: "http://b"}}})
		}
		return okFor(req, protocol.BrowserAutomationResult{BrowserID: req.Command.BrowserID})
	}
	t1, _ := b.Register(h1.client("Kaji"))
	t2, _ := b.Register(h2.client("Kaji"))
	resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}})
	if !resp.OK || len(resp.Result.Tabs) != 2 {
		t.Fatalf("want both hosts' tabs, got %+v", resp)
	}
	if resp.Result.Tabs[0].BrowserHost.BrowserHostID != t1.BrowserHostID || resp.Result.Tabs[1].BrowserHost.BrowserHostID != t2.BrowserHostID {
		t.Fatal("tabs must carry their host")
	}
	b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdReload, BrowserID: tabB}})
	if len(h2.requests()) != 2 || len(h1.requests()) != 1 {
		t.Fatalf("reload of tab B should go to host 2: h1=%d h2=%d", len(h1.requests()), len(h2.requests()))
	}

	// close_tab clears the affinity, so the closed tab can no longer be routed among two hosts.
	b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdCloseTab, BrowserID: tabB}})
	resp = b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdReload, BrowserID: tabB}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrTabNotFound {
		t.Fatalf("want browser_tab_not_found after close, got %+v", resp.Error)
	}
}

func TestUnsupportedCommandRejectedBeforeSending(t *testing.T) {
	b := NewBroker(time.Second)
	h := &fakeHost{conn: "c1", broker: b}
	b.Register(h.client("Headless Kaji", protocol.BrowserCmdListTabs, protocol.BrowserCmdNewTab))
	resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tabA}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrUnsupported || !strings.Contains(resp.Error.Message, "Headless Kaji") {
		t.Fatalf("want browser_unsupported naming the host, got %+v", resp.Error)
	}
	if len(h.requests()) != 0 {
		t.Fatal("unsupported command reached the host")
	}
}

func TestUnregisterStrandsTabsAndReconnectReclaimsThem(t *testing.T) {
	b := NewBroker(time.Second)
	h1 := &fakeHost{conn: "c1", broker: b}
	h1.answer = func(req protocol.BrowserAutomationRequest) (protocol.BrowserAutomationResponse, bool) {
		return okFor(req, protocol.BrowserAutomationResult{BrowserID: tabA})
	}
	other := &fakeHost{conn: "c2", broker: b}
	c1 := h1.client("Kaji")
	c1.InstanceID = "window-1"
	_, unregister := b.Register(c1)
	b.Register(other.client("Kaji"))
	b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab}, BrowserHostID: b.ListHosts()[0].BrowserHostID})
	unregister()

	resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdReload, BrowserID: tabA}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrNoHost || len(other.requests()) != 0 {
		t.Fatalf("stranded tab must not route to another host, got %+v", resp.Error)
	}

	// The same window reconnecting on a new connection gets the same host ID and its tabs back.
	again := &fakeHost{conn: "c3", broker: b, answer: h1.answer}
	c3 := again.client("Kaji")
	c3.InstanceID = "window-1"
	b.Register(c3)
	if resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdReload, BrowserID: tabA}}); !resp.OK {
		t.Fatalf("reconnected host should reclaim its tab, got %+v", resp.Error)
	}
}

func TestTimeoutAndDisconnectClearPending(t *testing.T) {
	b := NewBroker(50 * time.Millisecond)
	h := &fakeHost{conn: "c1", broker: b}
	b.Register(h.client("Kaji"))
	resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tabA}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrTimeout || !resp.Error.Retryable || b.PendingCount() != 0 {
		t.Fatalf("want retryable timeout and no pending, got %+v pending=%d", resp.Error, b.PendingCount())
	}

	b2 := NewBroker(5 * time.Second)
	h2 := &fakeHost{conn: "c9", broker: b2}
	b2.Register(h2.client("Kaji"))
	done := make(chan protocol.BrowserAutomationResponse, 1)
	go func() {
		done <- b2.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tabA}})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for b2.PendingCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	b2.UnregisterConnection("c9")
	resp = <-done
	if resp.OK || resp.Error.Code != protocol.BrowserErrNoHost || !resp.Error.Retryable || b2.PendingCount() != 0 {
		t.Fatalf("disconnect should fail the pending request, got %+v", resp.Error)
	}
}

// A command that got no answer may have run, so only one that reads may be offered for another try: a second click can submit a form twice.
func TestUnansweredActionIsNotRetryable(t *testing.T) {
	const url = "https://example.com/"
	commands := []struct {
		cmd       protocol.BrowserAutomationCommand
		retryable bool
	}{
		{protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}, true},
		{protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdScreenshot, BrowserID: tabA}, true},
		{protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdLogs, BrowserID: tabA}, true},
		{protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tabA, Ref: "@e1"}, false},
		{protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdKeypress, BrowserID: tabA, Key: "Enter"}, false},
		{protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdReload, BrowserID: tabA}, false},
		{protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: url}, false},
	}
	for _, how := range []struct {
		name, code string
		timeout    time.Duration
		end        func(b *Broker, cancel context.CancelFunc)
	}{
		{"timeout", protocol.BrowserErrTimeout, time.Millisecond, func(*Broker, context.CancelFunc) {}},
		{"cancelled", protocol.BrowserErrTimeout, time.Minute, func(_ *Broker, cancel context.CancelFunc) { cancel() }},
		{"disconnected", protocol.BrowserErrNoHost, time.Minute, func(b *Broker, _ context.CancelFunc) { b.UnregisterConnection("c1") }},
	} {
		for _, tc := range commands {
			t.Run(how.name+"/"+tc.cmd.Command, func(t *testing.T) {
				b := NewBroker(how.timeout)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c := (&fakeHost{conn: "c1", broker: b}).client("Kaji")
				c.Send = func(protocol.BrowserAutomationRequest) error {
					how.end(b, cancel)
					return nil
				}
				b.Register(c)
				resp := b.Execute(ctx, ExecuteInput{Command: tc.cmd})
				if resp.OK || resp.Error.Code != how.code || resp.Error.Retryable != tc.retryable {
					t.Fatalf("got %+v, want %s with retryable %v", resp.Error, how.code, tc.retryable)
				}
				if again := strings.Contains(resp.Error.Message, "Try again"); again != tc.retryable {
					t.Fatalf("the message contradicts retryable: %s", resp.Error.Message)
				}
			})
		}
	}
}

func TestSendFailureAndForeignResponses(t *testing.T) {
	b := NewBroker(200 * time.Millisecond)
	c := HostClient{ConnectionID: "c1", HostKind: "Kaji", SupportedCommands: protocol.BrowserAutomationCommandNames, Send: func(protocol.BrowserAutomationRequest) error {
		return errors.New("socket closed")
	}}
	b.Register(c)
	resp := b.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tabA}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrUnknown || !strings.Contains(resp.Error.Message, "socket closed") || b.PendingCount() != 0 {
		t.Fatalf("want send failure, got %+v", resp.Error)
	}

	b2 := NewBroker(200 * time.Millisecond)
	h := &fakeHost{conn: "c1", broker: b2}
	h.answer = func(req protocol.BrowserAutomationRequest) (protocol.BrowserAutomationResponse, bool) {
		// Another connection's answer for this request must be ignored.
		if b2.Receive(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: req.Command.Command}), "intruder") {
			t.Error("response from a foreign connection was accepted")
		}
		f := protocol.BrowserFailure(req.RequestID, protocol.BrowserErrStaleRef, "stale", false)
		f.Dialogs = []protocol.BrowserDialogEvent{{Type: "alert", Message: "hi", Action: "accepted"}}
		return f, true
	}
	b2.Register(h.client("Kaji"))
	resp = b2.Execute(context.Background(), ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tabA, Ref: "@e1"}})
	if resp.OK || resp.Error.Code != protocol.BrowserErrStaleRef || len(resp.Dialogs) != 1 {
		t.Fatalf("typed failure should propagate with dialogs, got %+v", resp)
	}
	if got := Summarize(resp); !strings.Contains(got, "stale") || !strings.Contains(got, `accepted alert "hi"`) {
		t.Fatalf("summary missing stale ref or dialog: %q", got)
	}
	if h.requests()[0].Command.Button != "left" {
		t.Fatal("click button should default to left")
	}
}

func TestResolveUploadFilesStaysInWorkspace(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	files, err := ResolveUploadFiles(root, []string{"a.txt"})
	if err != nil || len(files) != 1 || files[0].Name != "a.txt" || files[0].DataBase64 != "aGVsbG8=" || !strings.HasPrefix(files[0].MimeType, "text/plain") {
		t.Fatalf("unexpected upload resolution %+v %v", files, err)
	}
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, p := range []string{"../x", outside, "link.txt", "kaji.db"} {
		if _, err := ResolveUploadFiles(root, []string{p}); err == nil {
			t.Errorf("%s: expected rejection", p)
		}
	}
	if _, err := ResolveUploadFiles("", []string{"a.txt"}); err == nil {
		t.Error("upload without workspace should fail")
	}
}

func TestNormalizeBrowserHTTPURL(t *testing.T) {
	cases := map[string]string{
		"localhost:3000":       "http://localhost:3000",
		"https://example.com":  "https://example.com",
		" example.com/a ":      "http://example.com/a",
		"javascript:alert(1)":  "",
		"ftp://example.com":    "",
		"file:///etc/passwd":   "",
		"exa mple.com":         "",
		"":                     "",
		"HTTP://Example.com/x": "HTTP://Example.com/x",
	}
	for in, want := range cases {
		if got := protocol.NormalizeBrowserHTTPURL(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
