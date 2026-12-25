//go:build !js

package mobile

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileWaitingSessions covers the phone's row of a workspace whose session ended its turn to wait: it says what it waits for, in the color of a workspace at work.
func MobileWaitingSessions(t *testing.T) {
	app, st := startSpaces(t, "Mac Studio", nil)
	app.Post(func() {
		sessions := slices.Clone(st.Sessions.GetUntracked())
		for i := range sessions {
			a := &sessions[i]
			switch a.ID {
			case "session-main":
				a.WaitingOn = &protocol.SessionWaitingOn{SessionIDs: []string{"a", "b"}, Subagents: 1}
			case "session-relay":
				a.WaitingOn = &protocol.SessionWaitingOn{Lock: "build"}
			}
		}
		st.Sessions.Set(sessions)
	})
	app.WaitFor("id:ws-row-main >> text:Waiting for 3 sessions", 3*time.Second)
	app.WaitFor("id:ws-row-relay >> text:Waiting for lock build", 3*time.Second)
	app.Settle()
	app.Screenshot("waiting-sessions/phone")
}
