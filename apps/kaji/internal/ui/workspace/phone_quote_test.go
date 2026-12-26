package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSwipeQuotesAReply pulls a reply to the left: far enough quotes it in the next message, and a short pull, one the user takes back and one to the right do nothing. Its long press offers the same.
func TestPhoneSwipeQuotesAReply(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	quotes := func() []protocol.SessionAttachment { return s.state.PendingAttachments.GetUntracked() }
	for what, path := range map[string][]core.Point{
		"a short pull":      {{X: -22}, {X: -50}},
		"a pull taken back": {{X: -22}, {X: -90}, {X: -30}},
		"a pull right":      {{X: 22}, {X: 90}},
	} {
		s.Pan("id:assistant-message", path...)
		s.Settle()
		if got := quotes(); len(got) != 0 {
			t.Fatalf("%s quotes %+v", what, got)
		}
	}
	quoted := func(what string) {
		t.Helper()
		s.WaitUntil(3*time.Second, func() bool { return len(quotes()) == 1 })
		if got := quotes()[0]; got.Type != protocol.AttachmentResponseQuote || got.Path != "m1" || !strings.HasPrefix(got.Data, "Found it") {
			t.Fatalf("%s quotes %+v", what, got)
		}
	}
	s.Pan("id:assistant-message", core.Point{X: -22}, core.Point{X: -90})
	quoted("a pull")
	s.WaitUntil(3*time.Second, func() bool { return s.Find("id:session-composer-input").Focused })

	s.Post(func() { s.state.PendingAttachments.Set(nil) })
	s.LongPress("id:assistant-message")
	s.WaitFor("id:message-quote", 3*time.Second)
	s.Press("id:message-quote")
	quoted("the menu")
}
