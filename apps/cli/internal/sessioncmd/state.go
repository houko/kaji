//go:build !js

package sessioncmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionStates are the states a list shows, in its order: what may need someone first and what is over last.
var sessionStates = []string{
	protocol.HookStateRunning, protocol.HookStateNeedsInput, protocol.HookStateWaitingInput, protocol.HookStateFailed, protocol.HookStateWaiting,
	protocol.HookStateWaitingReset, protocol.HookStateDone, protocol.HookStateClosed, protocol.HookStateArchived,
}

// sessionState is the session's state in the words the control center uses too.
func sessionState(a protocol.SessionSnapshot) string { return protocol.SessionHookState(a) }

// stateLabel is sessionState with the reason a finished session is kept, as in "done, kept: uncommitted changes".
func stateLabel(a protocol.SessionSnapshot) string {
	state := sessionState(a)
	if a.Finish != nil && a.Finish.Kept != nil && !a.Archived {
		state += ", kept: " + a.Finish.Kept.Text()
	}
	return state
}

// activityLabels name what a session does, and nothing between turns, as its state says more; a kind without one, from a newer daemon, does not get here as protocol.SessionActivity reads it as working.
var activityLabels = map[protocol.ActivityKind]string{
	protocol.ActivityWorking:  "working",
	protocol.ActivityWriting:  "writing code",
	protocol.ActivityTesting:  "running tests",
	protocol.ActivityBuilding: "compiling",
	protocol.ActivityReading:  "reading",
	protocol.ActivityCommand:  "running command",
	protocol.ActivityWaiting:  "waiting",
}

// waitingLabel says what a session that ended its turn waits for, "" when it does not wait.
func waitingLabel(w *protocol.SessionWaitingOn) string {
	if w == nil {
		return ""
	}
	var parts []string
	count := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	count(len(w.SessionIDs), "session", "sessions")
	count(w.Subagents, "background subagent", "background subagents")
	if w.Lock != "" {
		parts = append(parts, "lock "+w.Lock)
	}
	return strings.Join(parts, ", ")
}

// turnElapsed is how long the running turn has taken, "" between turns.
func turnElapsed(a protocol.SessionSnapshot) string {
	if a.TurnStartedAt == nil {
		return ""
	}
	return max(time.Since(*a.TurnStartedAt), 0).Truncate(time.Second).String()
}

// failureReason says in one line why a session's last turn failed, "" when it did not.
func failureReason(a protocol.SessionSnapshot) string {
	if a.Status != protocol.SessionStatusError {
		return ""
	}
	return cmdutil.OneLine(a.LastError, 120)
}
