//go:build !js

package thread

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fitsPhone fails for a button of s that is no full target or leaves a screen of width points.
func fitsPhone(t *testing.T, s phoneScene, width core.Points) {
	t.Helper()
	for _, role := range []string{"button", "tab"} {
		for _, v := range s.Query("role:" + role) {
			f, slop := v.WindowFrame(), v.Props.HitSlop
			if w, h := f.Size.Width+slop.Left+slop.Right, f.Size.Height+slop.Top+slop.Bottom; w < 43.5 || h < 43.5 {
				t.Errorf("%s %q is %.0fx%.0f", v.Props.TestID, v.Props.Label, w, h)
			}
			if f.Origin.X < -1 || f.Origin.X+f.Size.Width > width+1 {
				t.Errorf("%s %q leaves the screen: %+v", v.Props.TestID, v.Props.Label, f)
			}
		}
	}
}

// TestPhoneRuleSheet makes a rule of what the session said: closing the sheet keeps it for later, and it is adopted once it says what applies where.
func TestPhoneRuleSheet(t *testing.T) {
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			s := startPhone(t, core.Environment{Locale: lang, FontScale: 1.3}, core.Size{Width: 320, Height: 640}, loginTurn(), PhoneView)
			// A short sheet disables scrolling when all rows fit. Press the same control in either layout.
			press := func(id string) {
				t.Helper()
				for parent := s.Find(id).Parent; parent != nil && parent.Kind != nsgotest.KindModal; parent = parent.Parent {
					if parent.Kind == nsgotest.KindScroll && !parent.Scroll.Behavior.NoScroll {
						s.ScrollIntoView(id)
						break
					}
				}
				s.Press(id)
			}
			open := func() {
				s.LongPress("id:assistant-message >> nth=0")
				s.WaitFor("id:message-rule", 3*time.Second)
				s.Press("id:message-rule")
				s.WaitFor("id:rule-dialog >> id:rule-body", 3*time.Second)
				s.Settle()
			}
			open()
			fitsPhone(t, s, 320)
			if s.Enabled("id:rule-adopt") {
				t.Fatal("a rule without a text can be adopted")
			}
			s.Type("id:rule-body", "Refresh a token once at a time")
			s.Back()
			s.WaitForGone("id:rule-body", 3*time.Second)
			var kept []state.RuleSuggestion
			for _, p := range s.state.Instructions.GetUntracked().Suggestions {
				kept = append(kept, p)
			}
			if len(kept) != 1 || kept[0].Body != "Refresh a token once at a time" || !strings.Contains(kept[0].Reason, "Found it") {
				t.Fatalf("closing the sheet kept %+v", kept)
			}

			open()
			if got := s.Find("id:rule-body").Text; got != kept[0].Body {
				t.Fatalf("the sheet opens again with %q", got)
			}
			press("id:rule-scope-global")
			s.WaitUntil(3*time.Second, func() bool { return s.Enabled("id:rule-adopt") })
			press("id:rule-adopt")
			s.WaitForGone("id:rule-body", 3*time.Second)
			rules := s.state.Instructions.GetUntracked().Rules
			if len(rules) != 1 || rules[0].Scope != "global" || rules[0].Body != kept[0].Body {
				t.Fatalf("adopting made %+v", rules)
			}

			// The next one can change it, and shows what it says now.
			open()
			if s.Exists("id:rule-destination") {
				t.Error("a rule can be changed before it has a scope")
			}
			press("id:rule-scope-global")
			s.WaitFor("id:rule-destination-"+rules[0].ID, 3*time.Second)
			press("id:rule-destination-" + rules[0].ID)
			s.WaitFor("id:rule-before >> text:"+rules[0].Body, 3*time.Second)
			s.Settle()
			fitsPhone(t, s, 320)
		})
	}
}

// TestPhoneSideChat asks beside the conversation: the sheet shows the exchange as the conversation would, stops the answer and brings a finished one over.
func TestPhoneSideChat(t *testing.T) {
	s, h := startLive(t, loginTurn(), PhoneView)
	side := protocol.SessionSnapshot{ID: "side", WorkspaceID: "w", Cwd: "/work", Title: "Which files did you read?", Provider: "claude", ParentSessionID: "a", SideChatOf: "a", Status: protocol.SessionStatusRunning}
	put := func(status protocol.SessionStatus, rows ...protocol.TimelineItem) {
		s.Post(func() {
			side.Status = status
			s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
				return append(slices.DeleteFunc(slices.Clone(all), func(a protocol.SessionSnapshot) bool { return a.ID == side.ID }), side)
			})
			out := make([]protocol.TimelineRow, len(rows))
			for i, it := range rows {
				it.TurnID = "s"
				out[i] = protocol.TimelineRow{SessionID: side.ID, Sequence: int64(i + 1), Item: it}
			}
			s.state.TimelineSignal(side.ID).Set(out)
		})
	}
	asked := protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Which files did you read?"}
	put(protocol.SessionStatusRunning, asked)
	s.Post(func() { s.state.OpenSideChat(side.ID) })
	const sheet = "id:compact-side-chat-sheet >> "
	s.WaitFor(sheet+"id:side-chat-conversation >> text:Which files did you read?", 3*time.Second)
	s.WaitFor(sheet+"id:side-chat-stop", 3*time.Second)
	s.Settle()
	fitsPhone(t, s, 390)
	if s.Exists("id:side-chat-add-to-chat") {
		t.Error("an unfinished answer can be added to the conversation")
	}
	s.Press("id:side-chat-stop")
	s.WaitUntil(3*time.Second, func() bool { return h.count(protocol.MsgAbortSessionReq) == 1 })

	put(protocol.SessionStatusIdle, asked, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "s1", Text: "Three: refresh.go, store.go and client.go."})
	s.WaitFor(sheet+"text:/refresh.go, store.go/", 3*time.Second)
	s.WaitForGone("id:side-chat-stop", 3*time.Second)
	s.Type("id:side-chat-composer", "And which tests?")
	s.Press("id:side-chat-send")
	s.WaitUntil(3*time.Second, func() bool { return h.count(protocol.MsgSendSessionMsgReq) == 1 })
	var sent protocol.SendSessionMessageRequest
	h.last(t, protocol.MsgSendSessionMsgReq, &sent)
	if sent.SessionID != side.ID || sent.Text != "And which tests?" {
		t.Fatalf("the side chat sent %+v", sent)
	}

	s.Press("id:side-chat-add-to-chat")
	s.WaitForGone("id:side-chat-conversation", 3*time.Second)
	s.WaitUntil(3*time.Second, func() bool {
		return slices.ContainsFunc(s.state.PendingAttachments.GetUntracked(), func(a protocol.SessionAttachment) bool { return a.Type == protocol.AttachmentSideChatResult })
	})
}

// TestPhoneRestackCard settles a restack that changed the code, on a narrow phone in large text.
func TestPhoneRestackCard(t *testing.T) {
	restack := protocol.Restack{ID: "r", WorkspaceID: "w", Branch: "fix/login", OldHead: "0123456789abcdef", OldCommits: 3, NewCommits: 1, Pushed: true, Status: protocol.RestackMismatch,
		Files: []protocol.RestackFileStat{{Path: "packages/session/refresh/refresh.go", Additions: 12, Deletions: 3}, {Path: "go.mod", Additions: 1}}}
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			s := startPhone(t, core.Environment{Locale: lang, FontScale: 1.3}, core.Size{Width: 320, Height: 640}, append(loginTurn(), protocol.TimelineItem{Type: protocol.TimelineRestack, Restack: &restack}), PhoneView)
			s.WaitFor("id:restack-card >> id:restack-files", 3*time.Second)
			s.ScrollIntoView("id:restack-keep")
			s.Settle()
			fitsPhone(t, s, 320)
			s.Press("id:restack-reset")
			s.WaitFor("id:restack-reset-confirm", 3*time.Second)
			s.Press("id:restack-reset-cancel")
			s.WaitForGone("id:restack-reset-confirm", 3*time.Second)
		})
	}

	s, h := startLive(t, append(loginTurn(), protocol.TimelineItem{Type: protocol.TimelineRestack, Restack: &restack}), PhoneView)
	s.ScrollIntoView("id:restack-keep")
	s.Press("id:restack-keep")
	s.WaitUntil(3*time.Second, func() bool { return h.count(protocol.MsgWorkspaceRestackResolveReq) == 1 })
	var req protocol.WorkspaceRestackResolveRequest
	h.last(t, protocol.MsgWorkspaceRestackResolveReq, &req)
	if req.RestackID != "r" || req.Action != protocol.RestackActionKeep {
		t.Fatalf("Keep asked for %+v", req)
	}
}

// TestPhoneVisual shows a page a session published, opens it in a sheet with its actions, and says so when its file is gone.
func TestPhoneVisual(t *testing.T) {
	h := newRecordingHost(t)
	h.answer(protocol.MsgFileReadReq, protocol.FileReadResponse{Content: "<p>Test time by package</p>"})
	s := startPhoneOn(t, h.url, core.Environment{Locale: "en", HasWebView: true}, core.Size{Width: 390, Height: 844}, nil, PhoneView)
	s.WaitUntil(10*time.Second, func() bool { return s.state.Client() != nil })
	show := func(seq int64, id string) {
		s.Post(func() {
			s.state.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Fix the login on phones", Cwd: "/work"}})
			s.state.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w", Cwd: "/work", Title: "Fix the login on phones", Provider: "claude", Status: protocol.SessionStatusIdle}})
			s.state.OpenSession("a")
			s.state.TimelineSignal("a").Set([]protocol.TimelineRow{{SessionID: "a", Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineVisual, VisualID: id, Title: "Test time by package", VisualHeight: 240, TurnID: "t"}}})
		})
	}
	// What the app loads on connecting replaces what a test puts in its place.
	s.WaitUntil(10*time.Second, func() bool {
		show(1, "v1")
		s.Settle()
		return s.Exists("id:visual-webview-v1")
	})
	fitsPhone(t, s, 390)
	s.Press("id:visual-expand-v1")
	s.WaitFor("id:visual-expanded-v1 >> id:visual-expanded-webview-v1", 3*time.Second)
	s.Settle()
	fitsPhone(t, s, 390)
	if f := s.Find("id:visual-expanded-webview-v1").WindowFrame(); f.Size.Height < 500 || f.Size.Width < 389 {
		t.Errorf("the open page is %.0fx%.0f", f.Size.Width, f.Size.Height)
	}
	s.Press("id:visual-copy-v1")
	s.WaitUntil(3*time.Second, func() bool { return strings.Contains(s.Clipboard, "Test time by package") })
	s.Back()
	s.WaitForGone("id:visual-expanded-webview-v1", 3*time.Second)

	// A pressed link waits for the user.
	s.PostMessage("id:visual-webview-v1", `{"kajiVisualLink":"https://example.com/benchmarks"}`)
	s.WaitFor("id:visual-link-open-v1", 3*time.Second)
	if len(s.OpenedURLs) != 0 {
		t.Fatalf("a link opened by itself: %v", s.OpenedURLs)
	}
	s.Press("id:visual-link-open-v1")
	s.WaitUntil(3*time.Second, func() bool { return slices.Contains(s.OpenedURLs, "https://example.com/benchmarks") })

	h.answer(protocol.MsgFileReadReq, protocol.FileReadResponse{})
	show(2, "v2")
	s.WaitFor("id:visual-unavailable-v2", 5*time.Second)
	if s.Enabled("id:visual-expand-v2") {
		t.Error("a page that is gone opens")
	}
}

// TestPhoneUnreadHistoryIsNotEmpty checks that a conversation offers a first message only once its history is known to be empty.
func TestPhoneUnreadHistoryIsNotEmpty(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, nil, PhoneView)
	if s.Exists("id:thread-empty") || s.Exists("id:timeline-loading") {
		t.Fatal("a conversation that was just opened says that it is empty or slow")
	}
	s.WaitFor("id:timeline-loading", 3*time.Second)
	if s.Exists("id:thread-empty") {
		t.Fatal("a conversation that loads offers a first message")
	}
	s.Post(func() { s.state.SelectedSessionID.Set("b") })
	s.WaitForGone("id:timeline-loading", 3*time.Second)
	s.WaitFor("id:timeline-loading", 3*time.Second)
	s.Post(func() { s.state.SelectedSessionID.Set("a") })
	s.Post(func() { s.state.TimelineView("a").Loaded.Set(true) })
	s.WaitFor("id:thread-empty", 3*time.Second)
	if s.Exists("id:timeline-loading") {
		t.Fatal("an empty conversation still loads")
	}
}

// TestPhoneSyncStatusFits says that a conversation could not catch up, within a narrow screen in large text.
func TestPhoneSyncStatusFits(t *testing.T) {
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			s := startPhone(t, core.Environment{Locale: lang, FontScale: 1.3}, core.Size{Width: 320, Height: 640}, loginTurn(), PhoneView)
			s.Post(func() { s.state.TimelineView("a").Status.Set(state.TimelineSyncFailed) })
			s.WaitFor("id:timeline-sync-retry", 3*time.Second)
			s.Settle()
			if f := s.Find("id:timeline-sync-status").WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320 {
				t.Errorf("the status leaves the screen: %+v", f)
			}
			fitsPhone(t, s, 320)
		})
	}
}
