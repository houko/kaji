//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneShowsAPhotoOnItsWay attaches to a host that never takes the upload.
func TestPhoneShowsAPhotoOnItsWay(t *testing.T) {
	for name, attach := range map[string]func(s phoneScene){
		"photo": func(s phoneScene) { s.state.AttachBytes("photo.png", "image/png", []byte("png")) },
		"file":  func(s phoneScene) { s.state.AttachBytes("notes.txt", "text/plain", []byte("notes")) },
	} {
		t.Run(name, func(t *testing.T) {
			s, host := startLive(t, loginTurn(), threadPage)
			attach(s)
			s.WaitFor("id:composer-upload", 3*time.Second)
			s.WaitFor("id:composer-send", 3*time.Second)
			s.Type("id:session-composer-input", "Fix this layout")
			s.Settle()
			if s.Enabled("id:composer-send") {
				t.Error("the message can go without its attachment")
			}
			fitsPhone(t, s, 390)
			s.Press("id:composer-upload")
			s.WaitForGone("id:composer-upload", 3*time.Second)
			s.Press("id:composer-send")
			s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSendSessionMsgReq) == 1 })
		})
	}
}

// TestPhoneSendsToANewSession holds Send in a conversation and picks a new session for what was written.
func TestPhoneSendsToANewSession(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	s.Type("id:session-composer-input", "Write the release notes")
	s.LongPress("id:composer-send")
	s.WaitFor("id:composer-send-and-new", 3*time.Second)
	s.Press("id:composer-send-and-new")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgCreateSessionReq) == 1 })
	var req protocol.CreateSessionRequest
	host.last(t, protocol.MsgCreateSessionReq, &req)
	if req.Prompt != "Write the release notes" || req.WorkspaceID != "w" {
		t.Fatalf("created %+v", req)
	}
	if n := host.count(protocol.MsgSendSessionMsgReq); n != 0 {
		t.Fatalf("the session on screen got %d messages", n)
	}
}

// TestPhoneSendsTheWordBeingComposed presses Send while the keyboard still composes the last word.
func TestPhoneSendsTheWordBeingComposed(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	// A message the host refuses comes back to the field.
	host.answer(protocol.MsgSendSessionMsgReq, protocol.SessionSnapshot{ID: "a", WorkspaceID: "w", Provider: "claude", Status: protocol.SessionStatusRunning})
	s.Type("id:session-composer-input", "Fix the ")
	s.Compose("id:session-composer-input", "login")
	s.Press("id:composer-send")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSendSessionMsgReq) == 1 })
	var req protocol.SendSessionMessageRequest
	host.last(t, protocol.MsgSendSessionMsgReq, &req)
	if req.Text != "Fix the login" {
		t.Errorf("sent %q", req.Text)
	}
	s.Settle()
	if field := s.Find("id:session-composer-input"); field.Text != "" || field.Composing != "" {
		t.Errorf("the field keeps %q and %q after sending", field.Text, field.Composing)
	}
}
