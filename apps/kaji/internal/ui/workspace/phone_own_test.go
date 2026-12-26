package workspace

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneListsWhatTheUserWrote goes back in a long conversation by the user's own messages, newest first and without what the daemon wrote for them, and from there to its end again.
func TestPhoneListsWhatTheUserWrote(t *testing.T) {
	var rows []protocol.TimelineItem
	for i, ask := range []string{"[Studio brief] Fix the login", "Why does the login fail", "Fix it for phones", "Now write it down"} {
		rows = append(rows, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: ask}, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: fmt.Sprint("m", i), Text: strings.Repeat("The later request holds a token that is no longer valid.\n\n", 30)})
	}
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, rows, PhoneView)
	s.Settle()
	if s.Exists("id:thread-own-open") {
		t.Fatal("the way back shows at the end of the conversation")
	}
	offset := func() core.Points { return s.Find("id:session-conversation").Offset.Y }
	end := offset()
	s.ScrollTo("id:session-conversation", core.Point{Y: end - 400})
	s.WaitFor("id:thread-own-open", 3*time.Second)
	s.Press("id:thread-own-open")
	s.WaitFor("id:thread-own >> text:Why does the login fail", 3*time.Second)
	s.Settle()
	if s.Exists("id:thread-own >> text:/Studio brief/") {
		t.Fatal("the list shows what the daemon wrote")
	}
	if newest, oldest := s.Find("id:thread-own >> text:Now write it down").WindowFrame(), s.Find("id:thread-own >> text:Why does the login fail").WindowFrame(); newest.Origin.Y >= oldest.Origin.Y {
		t.Fatalf("the newest message is at %v and the oldest at %v", newest, oldest)
	}
	s.Press("id:thread-own >> text:Fix it for phones")
	s.WaitForGone("id:thread-own >> text:Now write it down", 3*time.Second)
	s.Settle()
	view := s.Find("id:session-conversation").WindowFrame()
	if at := s.Find("id:user-message >> text:Fix it for phones").WindowFrame().Origin.Y - view.Origin.Y; at < 0 || at > 60 {
		t.Fatalf("the message is %v from the top of the conversation", at)
	}
	s.Press("id:thread-latest")
	s.WaitForGone("id:thread-own-open", 3*time.Second)
	if got := offset(); got < end-2 {
		t.Fatalf("the end is at %v, want %v", got, end)
	}
}
