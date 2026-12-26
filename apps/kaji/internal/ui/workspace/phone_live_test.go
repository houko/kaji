//go:build !js

package workspace

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// recordingHost is a host that writes down what it is asked and refuses it, except for the types with an answer.
type recordingHost struct {
	url string
	mu  sync.Mutex
	// calls are the requests of each type, and answers what a type gets instead of a refusal; a function answers by the request, with nil for a refusal.
	calls   map[string][]json.RawMessage
	answers map[string]any
}

func newRecordingHost(t *testing.T) *recordingHost {
	t.Helper()
	h := &recordingHost{calls: map[string][]json.RawMessage{}, answers: map[string]any{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			if json.Unmarshal(data, &env) != nil {
				continue
			}
			var out protocol.Envelope
			switch env.Type {
			case protocol.EnvelopeHello:
				out.Type = protocol.EnvelopeStatus
				out.Payload, _ = json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "host"})
			case protocol.EnvelopePing:
				out.Type, out.Timestamp = protocol.EnvelopePong, env.Timestamp
			case protocol.EnvelopeSession:
				var sm protocol.SessionMessage
				if json.Unmarshal(env.Payload, &sm) != nil || sm.RequestID == "" {
					continue
				}
				reply := protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: sm.RequestID, Error: "refused"}
				h.mu.Lock()
				h.calls[sm.Type] = append(h.calls[sm.Type], sm.Data)
				a, ok := h.answers[sm.Type]
				if by, isFunc := a.(func(json.RawMessage) any); isFunc {
					a = by(sm.Data)
					ok = a != nil
				}
				if ok {
					reply.Type, reply.Error = "answer", ""
					reply.Data, _ = json.Marshal(a)
				}
				h.mu.Unlock()
				out.Type = protocol.EnvelopeSession
				out.Payload, _ = json.Marshal(reply)
			default:
				continue
			}
			b, _ := json.Marshal(out)
			if conn.Write(r.Context(), websocket.MessageText, b) != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	h.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	return h
}

func (h *recordingHost) answer(kind string, with any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answers[kind] = with
}

func (h *recordingHost) count(kind string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls[kind])
}

func (h *recordingHost) total() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		n += len(c)
	}
	return n
}

// last reads the latest request of a type into out.
func (h *recordingHost) last(t *testing.T, kind string, out any) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if all := h.calls[kind]; len(all) == 0 {
		t.Fatalf("the host got no %s", kind)
	} else if err := json.Unmarshal(all[len(all)-1], out); err != nil {
		t.Fatal(err)
	}
}

// startLive is page on a phone connected to a recordingHost.
func startLive(t *testing.T, rows []protocol.TimelineItem, page func(*core.Scope, *state.AppState) core.Node) (phoneScene, *recordingHost) {
	t.Helper()
	h := newRecordingHost(t)
	s := startPhoneOn(t, h.url, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, rows, page)
	s.WaitUntil(10*time.Second, func() bool { return s.state.Client() != nil })
	// What the app loads on connecting replaces what a test puts in its place, so it has to be over first.
	n, since := 0, time.Now()
	s.WaitUntil(20*time.Second, func() bool {
		if now := h.total(); now != n {
			n, since = now, time.Now()
		}
		return n > 0 && time.Since(since) > 300*time.Millisecond
	})
	s.Settle()
	return s, h
}

func changesPage(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{newPhoneChanges(cx, app).render(cx)}}
}

func goFile(path string) protocol.CheckoutDiffFile {
	return protocol.CheckoutDiffFile{Path: path, Status: "modified", Additions: 1, Deletions: 1, OldContent: "one\ntwo\nthree\n", NewContent: "one\nTWO\nthree\n", Patch: "@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three\n"}
}

func (s phoneScene) showFiles(at string, files ...protocol.CheckoutDiffFile) {
	s.state.DiffMode.Set(protocol.DiffModeWorkingTree)
	s.state.SelectedDiffPath.Set(at)
	ws := core.Untracked(s.state.Scope, s.state.SelectedWorkspace)
	req, _ := s.state.DiffReview.Request(protocol.CheckoutDiffRequest{Cwd: ws.Cwd, BaseRef: ws.BaseBranch})
	s.state.DiffReview.Show(req, protocol.CheckoutDiffResponse{Files: files})
	s.Settle()
}

func (s phoneScene) openMenu() {
	s.Press("id:diff-more")
	s.Settle()
}

// TestPhoneDiscardKeepsToItsFile has the file leave the live diff at each step on the way to discarding it. The file that takes its place on screen must not be touched.
func TestPhoneDiscardKeepsToItsFile(t *testing.T) {
	s, host := startLive(t, nil, changesPage)
	a, b := goFile("a.go"), goFile("b.go")

	s.showFiles("b.go", a, b)
	s.openMenu()
	s.Press("id:diff-file-discard")
	s.WaitFor("id:diff-discard-confirm", 3*time.Second)
	s.showFiles("b.go", a)
	s.WaitForGone("id:diff-discard-confirm", 3*time.Second)

	s.showFiles("b.go", a, b)
	s.openMenu()
	s.showFiles("b.go", a)
	for _, row := range []string{"diff-file-stage", "diff-file-discard", "btn-diff-add-comment"} {
		if s.Exists("id:" + row) {
			t.Errorf("%s is offered for a file that has left the diff", row)
		}
	}
	s.Back()
	s.Settle()
	if n := host.count(protocol.MsgCheckoutDiscardReq); n != 0 {
		t.Fatalf("%d files were discarded", n)
	}

	// Another file in front of it changes what the page shows, not what the dialog is about.
	s.showFiles("", b)
	s.openMenu()
	s.Press("id:diff-file-discard")
	s.WaitFor("id:diff-discard-confirm", 3*time.Second)
	s.showFiles("", a, b)
	s.Press("id:diff-discard-confirm")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgCheckoutDiscardReq) == 1 })
	var req struct{ Paths []string }
	host.last(t, protocol.MsgCheckoutDiscardReq, &req)
	if len(req.Paths) != 1 || req.Paths[0] != "b.go" {
		t.Fatalf("discarded %q, want b.go", req.Paths)
	}
}

// TestPhoneCommentOutlivesAFailedSaveAndThePage checks that the text of a comment goes only once the host has it.
func TestPhoneCommentOutlivesAFailedSaveAndThePage(t *testing.T) {
	var shown *core.Signal[bool]
	s, host := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, true)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return changesPage(cx, app) }}
	})
	text := func(when string) {
		t.Helper()
		s.WaitFor("id:diff-comment-input", 3*time.Second)
		if got := s.Find("id:diff-comment-input").Text; got != "Say why" {
			t.Fatalf("%s the comment reads %q", when, got)
		}
	}
	s.showFiles("a.go", goFile("a.go"))
	s.openMenu()
	s.Press("id:btn-diff-add-comment")
	s.WaitFor("id:diff-comment-input", 3*time.Second)
	s.Type("id:diff-comment-input", "Say why")
	s.Press("id:diff-comment-save")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgReviewNoteUpsertReq) == 1 })
	s.WaitUntil(3*time.Second, func() bool { d, ok := s.state.ReviewNotes.Draft(); return ok && !d.Saving })
	text("after a failed save")

	shown.Set(false)
	s.Settle()
	s.state.SelectedWorkspaceID.Set("other")
	if _, ok := s.state.ReviewNotes.Draft(); ok {
		t.Error("another workspace has the comment")
	}
	s.state.SelectedWorkspaceID.Set("w")
	shown.Set(true)
	s.showFiles("a.go", goFile("a.go"))
	text("back on the page")

	var first, second protocol.ReviewNoteUpsertRequest
	host.last(t, protocol.MsgReviewNoteUpsertReq, &first)
	host.answer(protocol.MsgReviewNoteUpsertReq, protocol.ReviewNotesUpdate{WorkspaceID: "w"})
	s.Press("id:diff-comment-save")
	s.WaitForGone("id:diff-comment-input", 3*time.Second)
	host.last(t, protocol.MsgReviewNoteUpsertReq, &second)
	if n := second.Notes[0]; n.Body != "Say why" || n.File != "a.go" || n.StartLine != 1 || n.AnchorText != "TWO" || n.ID == "" || n.ID != first.Notes[0].ID {
		t.Fatalf("saved %+v after %+v", n, first.Notes[0])
	}
}

// TestPhoneCommentNeverHidesTheDock checks that the page's one step on gives way only to a comment that shows.
func TestPhoneCommentNeverHidesTheDock(t *testing.T) {
	s, host := startLive(t, nil, changesPage)
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Dirty: true})
	a, big := goFile("a.go"), goFile("big.go")
	big.TooLarge = true
	host.answer(protocol.MsgCheckoutDiffSubscribeReq, protocol.CheckoutDiffSubscribeResponse{SubscriptionID: "live", Diff: protocol.CheckoutDiffResponse{Files: []protocol.CheckoutDiffFile{a, big}}})
	off := func() bool {
		s.openMenu()
		defer func() {
			s.Back()
			s.WaitForGone("id:btn-diff-add-comment", 3*time.Second)
		}()
		return s.Find("id:btn-diff-add-comment").Props.Disabled
	}
	s.showFiles("big.go", a, big)
	s.WaitFor("id:diff-commit", 3*time.Second)
	if !off() {
		t.Error("a file without lines takes a comment")
	}
	s.showFiles("a.go", a, big)
	s.state.DiffIgnoreWhitespace.Set(true)
	s.Settle()
	if !off() {
		t.Error("the patch without whitespace takes a comment")
	}
	s.state.DiffIgnoreWhitespace.Set(false)
	s.Settle()

	s.openMenu()
	s.Press("id:btn-diff-add-comment")
	s.WaitFor("id:diff-comment-input", 3*time.Second)
	if s.Exists("id:diff-commit") {
		t.Error("the dock stays under a comment being written")
	}
	s.Type("id:diff-comment-input", "Say why")
	s.showFiles("big.go", a, big)
	if s.Exists("id:diff-comment-input") || !s.Exists("id:diff-commit") {
		t.Error("another file shows neither the comment nor the dock")
	}
	s.showFiles("a.go", a, big)
	if !s.Exists("id:diff-comment-input") || s.Find("id:diff-comment-input").Text != "Say why" {
		t.Error("the comment is gone on the way back to its file")
	}
}

// TestPhoneLoadsAFileLeftOutOfTheDiff checks what the page says of a file the diff had no room for, and that loading it asks for a rename by both paths and keeps the file where it is, also once its header shows that it is generated.
func TestPhoneLoadsAFileLeftOutOfTheDiff(t *testing.T) {
	s, host := startLive(t, nil, changesPage)
	full := goFile("new.go")
	full.Status, full.OldPath = "renamed", "old.go"
	left := full
	left.OldContent, left.NewContent, left.Patch, left.Deferred, left.OldBlob, left.NewBlob = "", "", "", true, "0a", "0b"
	full.Generated, full.GeneratedReason = true, protocol.GeneratedReasonHeader
	host.answer(protocol.MsgCheckoutDiffReq, protocol.CheckoutDiffResponse{Files: []protocol.CheckoutDiffFile{full}})

	s.showFiles("new.go", left, goFile("z.go"))
	s.WaitFor(`id:diff-file-notice >> text:"Too many changes; this file was not loaded"`, 3*time.Second)
	s.Press("id:diff-file-load")
	s.WaitFor("id:diff-viewer", 3*time.Second)
	if s.Exists("id:diff-file-notice") {
		t.Error("the loaded file still shows why it was left out")
	}
	var req protocol.CheckoutDiffRequest
	host.last(t, protocol.MsgCheckoutDiffReq, &req)
	if !slices.Equal(req.Paths, []string{"new.go", "old.go"}) || !req.LoadGenerated {
		t.Errorf("asked for %q, load %v", req.Paths, req.LoadGenerated)
	}
	if first, second := s.Find("id:diff-file-new.go").WindowFrame().Origin.X, s.Find("id:diff-file-z.go").WindowFrame().Origin.X; first > second {
		t.Error("loading the file moved it behind the others")
	}

	// Another edit with the same line counts leaves the file out again.
	left.NewBlob = "0c"
	s.showFiles("new.go", left, goFile("z.go"))
	s.WaitFor("id:diff-file-load", 3*time.Second)

	// A file too large for its contents shows the patch it has.
	big := goFile("big.go")
	big.TooLarge, big.OldContent, big.NewContent = true, "", ""
	big.Patch = "diff --git a/big.go b/big.go\n--- a/big.go\n+++ b/big.go\n" + big.Patch
	s.showFiles("big.go", big)
	s.WaitFor("id:diff-viewer-patch >> text:TWO", 3*time.Second)
	if s.Exists("id:diff-file-notice") {
		t.Error("a file with a patch says it is not shown")
	}
}

// TestPhoneChangesOfferOneCommit has the next step be the commit itself, which the page offers once, and beside another step again.
func TestPhoneChangesOfferOneCommit(t *testing.T) {
	s, _ := startLive(t, nil, changesPage)
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Dirty: true})
	s.showFiles("a.go", goFile("a.go"))
	s.WaitFor("id:diff-commit", 3*time.Second)
	if next := core.Untracked(s.state.Scope, s.state.Ship.Next).Kind; next != state.ShipCommit {
		t.Fatalf("the next step is %v", next)
	}
	if s.Exists("id:ship-primary") {
		t.Error("the page offers the commit twice")
	}
	s.Press("id:diff-commit")
	s.WaitFor("id:ship-commit-only", 3*time.Second)
	s.WaitFor("id:ship-commit-message", 3*time.Second)
	s.Back()
	s.WaitForGone("id:ship-commit-only", 3*time.Second)

	s.state.Projects.Set([]protocol.Project{{ID: "p", Path: "/work", RemoteURL: "https://example.com/r.git"}})
	s.WaitFor("id:ship-primary", 3*time.Second)
	if !s.Exists("id:diff-commit") {
		t.Error("the commit alone is gone beside the delivery")
	}
}

func threadPage(cx *core.Scope, app *state.AppState) core.Node { return PhoneView(cx, app) }

// TestPhoneSendDeniesTheRequestOnScreen denies a permission on a host that refuses the answer first, and then has a question on screen with a permission of the same session behind it.
func TestPhoneSendDeniesTheRequestOnScreen(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	at := time.Now().Add(-time.Hour)
	ask := func(permission string, questions ...protocol.SessionQuestionRequest) {
		s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
			a := all[0]
			a.PendingQuestions = questions
			a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: permission, SessionID: "a", ToolName: "Bash", CreatedAt: at.Add(time.Minute)}}
			return append([]protocol.SessionSnapshot{a}, all[1:]...)
		})
		s.Settle()
	}
	ask("p1")
	if got := s.Find("id:session-composer-input").Input.Placeholder; got != "Deny and say why" {
		t.Errorf("the composer offers %q while a permission shows", got)
	}
	s.Type("id:session-composer-input", "Not on main")
	s.Press("id:composer-send")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgPermissionRespReq) == 1 })
	var req protocol.PermissionResponseRequest
	host.last(t, protocol.MsgPermissionRespReq, &req)
	if req.PermissionID != "p1" || req.Decision != protocol.PermissionDeny || req.Message != "Not on main" {
		t.Fatalf("answered %+v", req)
	}
	// The host refused, so the request waits again and so does the reason.
	s.WaitUntil(3*time.Second, func() bool {
		return s.state.ComposerDraft.GetUntracked() == "Not on main" && len(s.state.Session("a").PendingPermissions) == 1
	})
	host.answer(protocol.MsgPermissionRespReq, nil)
	s.Settle()
	s.Press("id:composer-send")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgPermissionRespReq) == 2 })
	s.Settle()
	if draft := s.state.ComposerDraft.GetUntracked(); draft != "" || host.count(protocol.MsgSendSessionMsgReq) != 0 {
		t.Fatalf("the reason stayed as %q or went out as a message", draft)
	}

	ask("p2", protocol.SessionQuestionRequest{ID: "q", SessionID: "a", CreatedAt: at, Questions: []protocol.SessionQuestionItem{{Question: "Which one?"}}})
	if got := s.Find("id:session-composer-input").Input.Placeholder; got != "Message" {
		t.Errorf("the composer offers %q while a question shows", got)
	}
	s.Type("id:session-composer-input", "The second one")
	s.Press("id:composer-send")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSendSessionMsgReq) == 1 })
	if host.count(protocol.MsgPermissionRespReq) != 2 {
		t.Fatal("a permission that is not on screen was denied")
	}
}

func TestPhoneStopIsOffWhileTheHostIsAway(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		a := all[0]
		a.Status = protocol.SessionStatusRunning
		return append([]protocol.SessionSnapshot{a}, all[1:]...)
	})
	s.Settle()
	if s.Find("id:composer-stop").Props.Disabled {
		t.Fatal("a running turn cannot be stopped")
	}
	*s.conn = "disconnected"
	s.state.ConnStatus.Set("disconnected")
	s.Settle()
	if !s.Find("id:composer-stop").Props.Disabled {
		t.Fatal("stop looks as if it could reach a host that is away")
	}
	*s.conn = "connected"
	s.state.ConnStatus.Set("connected")
	s.Settle()
	s.Press("id:composer-stop")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgAbortSessionReq) == 1 })
}

// TestPhoneThreadSheetsStayWithTheirConversation opens what acts on a conversation and then follows a notification to another one.
func TestPhoneThreadSheetsStayWithTheirConversation(t *testing.T) {
	var thread *phoneThread
	s, host := startLive(t, loginTurn(), func(cx *core.Scope, app *state.AppState) core.Node {
		thread = newPhoneThread(cx, app)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{thread.transcript(cx), thread.composer.render(cx), thread.sheets(cx)}}
	})
	s.state.Workspaces.Update(func(all []protocol.Workspace) []protocol.Workspace {
		return append(all[:len(all):len(all)], protocol.Workspace{ID: "w2", Title: "Other", Cwd: "/other"})
	})
	s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		return append(all[:len(all):len(all)], protocol.SessionSnapshot{ID: "b", WorkspaceID: "w2", Cwd: "/other", Provider: "claude", Status: protocol.SessionStatusRunning})
	})
	rows := s.state.TimelineSignal("a").GetUntracked()
	answer := rows[len(rows)-1]
	pr := &protocol.PullRequestInfo{Number: 7, State: "open", Forge: "github"}
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", PullRequest: pr})
	s.Settle()

	for id, sheet := range map[string]threadSheet{"thread-rewind-both": thread.rewinding, "thread-fork-confirm": thread.forking, "message-copy": thread.menu} {
		s.state.OpenSession("a")
		s.Settle()
		sheet.show(answer)
		s.WaitFor("id:"+id, 3*time.Second)
		s.state.OpenSession("b")
		s.WaitForGone("id:"+id, 3*time.Second)
	}

	s.state.OpenSession("a")
	thread.composer.steer.Set(true)
	s.Settle()
	s.state.OpenSession("b")
	s.Settle()
	if thread.composer.steer.GetUntracked() {
		t.Error("the next conversation steers because this one did")
	}

	// Even a sheet that is still on its way out acts on the conversation it was opened in.
	thread.rewinding.show(answer)
	s.WaitFor("id:thread-rewind-both", 3*time.Second)
	s.Press("id:thread-rewind-both")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgRewindSessionReq) == 1 })
	var req protocol.RewindSessionRequest
	host.last(t, protocol.MsgRewindSessionReq, &req)
	if req.SessionID != "a" || req.ToSequence != answer.Sequence {
		t.Fatalf("rewound %+v", req)
	}
}

// TestPhoneMergeStaysWithItsWorkspace asks to merge and then goes on with another workspace.
func TestPhoneMergeStaysWithItsWorkspace(t *testing.T) {
	var ship *phoneShip
	s, _ := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		ship = newPhoneShip(cx, app)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{ship.layers(cx)}}
	})
	s.state.Workspaces.Update(func(all []protocol.Workspace) []protocol.Workspace {
		return append(all[:len(all):len(all)], protocol.Workspace{ID: "w2", Title: "Other", Cwd: "/other"})
	})
	ship.asking.Set(state.ShipStep{Kind: state.ShipMerge, Confirm: true})
	ship.asks.Set(true)
	s.WaitFor("id:ship-confirm-run", 3*time.Second)
	s.state.SelectWorkspace("w2")
	s.WaitForGone("id:ship-confirm-run", 3*time.Second)
}

// TestPhoneRecoveredMessageWaitsForAnEmptyComposer checks that the line of a message withdrawn while another conversation was on screen shows when it can be taken back.
func TestPhoneRecoveredMessageWaitsForAnEmptyComposer(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	host.answer(protocol.MsgSessionQueueRemoveReq, nil)
	s.state.SelectedSessionID.Set("")
	s.Settle()
	s.state.EditQueuedMessage("a", protocol.QueuedMessage{ID: "m", Text: "withdrawn"})
	s.WaitUntil(3*time.Second, func() bool { return len(s.state.Chat.Recovered(s.state.Chat.SessionDraftKey("a"))) == 1 })
	s.state.SelectedSessionID.Set("a")
	s.Settle()
	s.state.ComposerDraft.Set("a draft")
	s.WaitFor("id:queue-recovered", 3*time.Second)
	if !s.Find("id:queue-recovered").Props.Disabled {
		t.Error("the message looks as if it could be taken back over a draft")
	}
	s.state.ComposerDraft.Set("")
	s.Settle()
	s.Press("id:queue-recovered")
	s.WaitForGone("id:queue-recovered", 3*time.Second)
	if got := s.state.ComposerDraft.GetUntracked(); got != "withdrawn" {
		t.Fatalf("the composer holds %q", got)
	}
}

// TestPhoneEditedMessageJoinsTheDraft edits a queued message while a draft waits in the composer.
func TestPhoneEditedMessageJoinsTheDraft(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	host.answer(protocol.MsgSessionQueueRemoveReq, nil)
	s.state.ComposerDraft.Set("a draft")
	s.state.EditQueuedMessage("a", protocol.QueuedMessage{ID: "m", Text: "withdrawn"})
	s.WaitUntil(3*time.Second, func() bool { return s.state.ComposerDraft.GetUntracked() == "withdrawn\n\na draft" })
	s.WaitUntil(3*time.Second, func() bool { return s.Find("id:session-composer-input").Focused })
	if s.Exists("id:queue-recovered") {
		t.Error("the message was put aside as well")
	}
}

// TestPhoneDetachKeepsToItsSession follows a notification to another sub-agent while the app asks whether to detach the first.
func TestPhoneDetachKeepsToItsSession(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		child, other := all[0], all[0]
		child.ParentSessionID = "lead"
		other.ID, other.ParentSessionID = "b", "lead"
		return []protocol.SessionSnapshot{child, other}
	})
	s.Settle()
	s.Press("id:subagent-parent-detach")
	s.WaitFor("id:subagent-parent-detach-confirm", 3*time.Second)
	s.state.SelectedSessionID.Set("b")
	s.Settle()
	s.Press("id:subagent-parent-detach-confirm")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSessionDetachReq) == 1 })
	var req protocol.DetachSessionRequest
	host.last(t, protocol.MsgSessionDetachReq, &req)
	if req.SessionID != "a" {
		t.Fatalf("detached %q, want the session the question was about", req.SessionID)
	}
}

// TestPhoneDockButtonsAreOneHeight has a comment to send beside a commit. Its label is one line, and the two buttons stay equally high where large text wraps it.
func TestPhoneDockButtonsAreOneHeight(t *testing.T) {
	s, host := startLive(t, nil, changesPage)
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Dirty: true})
	s.showFiles("a.go", goFile("a.go"))
	host.answer(protocol.MsgReviewNoteUpsertReq, protocol.ReviewNotesUpdate{WorkspaceID: "w", Notes: []protocol.ReviewNote{{ID: "n", WorkspaceID: "w", File: "a.go", StartLine: 2, EndLine: 2, Body: "Say why"}}})
	s.openMenu()
	s.Press("id:btn-diff-add-comment")
	s.WaitFor("id:diff-comment-input", 3*time.Second)
	s.Type("id:diff-comment-input", "Say why")
	s.Press("id:diff-comment-save")
	s.WaitFor("id:btn-send-review", 3*time.Second)
	for lang, label := range map[string]string{"en": "Send 1 comment", "ja": "コメント1件を送信", "zh-Hans": "发送 1 条评论"} {
		for _, scale := range []float32{1, 2} {
			s.SetEnvironment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: lang, FontScale: scale})
			s.WaitFor("id:btn-send-review >> text:"+label, 3*time.Second)
			commit, send := s.Find("id:diff-commit").WindowFrame(), s.Find("id:btn-send-review").WindowFrame()
			if commit.Size.Height != send.Size.Height || commit.Origin.Y != send.Origin.Y {
				t.Errorf("%s at %v: the commit is at %+v and the comments at %+v", lang, scale, commit, send)
			}
			if scale == 1 && send.Size.Height != 46 {
				t.Errorf("%s: %q is %v high", lang, label, send.Size.Height)
			}
		}
	}
}
