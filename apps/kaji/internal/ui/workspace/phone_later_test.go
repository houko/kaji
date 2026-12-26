//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSendsAMessageLater holds Send, picks a time, and finds the message in the conversation until then, with what can still be done about it.
func TestPhoneSendsAMessageLater(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	const text = "Check whether the nightly build passed"
	session := protocol.SessionSnapshot{ID: "a", WorkspaceID: "w", Provider: "claude", Status: protocol.SessionStatusIdle}
	waits := session
	waits.LaterMessages = []protocol.LaterMessage{{ID: "m", Text: text, SendAt: time.Now().AddDate(0, 0, 1)}}
	host.answer(protocol.MsgSessionLaterAddReq, protocol.LaterResponse{Session: waits})

	s.Type("id:session-composer-input", text)
	s.LongPress("id:composer-send")
	s.WaitFor("id:composer-send-later", 3*time.Second)
	s.Press("id:composer-send-later")
	s.WaitFor("id:composer-later-tomorrow", 3*time.Second)
	s.Settle()
	fitsPhone(t, s, 390)
	s.Press("id:composer-later-tomorrow")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSessionLaterAddReq) == 1 })
	var add protocol.LaterAddRequest
	host.last(t, protocol.MsgSessionLaterAddReq, &add)
	if at := add.SendAt.Local(); add.SessionID != "a" || add.Text != text || at.Hour() != 9 || !at.After(time.Now()) {
		t.Fatalf("asked for %+v, want 09:00 tomorrow", add)
	}
	if n := host.count(protocol.MsgSendSessionMsgReq); n != 0 {
		t.Fatalf("%d messages went at once", n)
	}
	s.WaitFor("id:later-row-m", 3*time.Second)
	if got := s.Find("id:session-composer-input").Text; got != "" {
		t.Errorf("the field keeps %q", got)
	}

	// A message that did not go says why, and is sent from here.
	waits.LaterMessages = []protocol.LaterMessage{{ID: "m", Text: text, SendAt: time.Now().Add(-time.Minute), Error: "usage limit"}}
	s.state.Sessions.Set([]protocol.SessionSnapshot{waits})
	s.WaitFor("text:Not sent: usage limit", 3*time.Second)
	host.answer(protocol.MsgSessionLaterChangeReq, protocol.LaterResponse{Session: session})
	s.Press("id:later-row-m")
	s.WaitFor("id:later-send-now", 3*time.Second)
	s.Press("id:later-send-now")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSessionLaterChangeReq) == 1 })
	var change protocol.LaterChangeRequest
	host.last(t, protocol.MsgSessionLaterChangeReq, &change)
	if change.MessageID != "m" || change.Action != protocol.LaterSendNow {
		t.Fatalf("asked for %+v", change)
	}
	s.WaitForGone("id:later-row-m", 3*time.Second)
}
