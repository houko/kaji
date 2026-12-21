package terminal

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// activityAttention is the input state for an agent waiting on the user (hook state needs-input); it resolves to idle with the needs_input attention reason.
const activityAttention = "attention"

// activityTracker is Paseo's TerminalActivityTracker: the latest coarse state an agent's hooks reported, starting unknown (no indicator), with finished attention recorded when working turns idle and kept until the user looks at the terminal.
type activityTracker struct {
	state     string // "", working or idle
	reason    string // "", finished or needs_input
	changedAt time.Time
}

// set applies a reported state (working, idle or attention) and reports whether the snapshot changed.
func (a *activityTracker) set(state string) bool {
	if state == protocol.TerminalActivityIdle && a.state == protocol.TerminalActivityWorking {
		return a.setState(protocol.TerminalActivityIdle, protocol.TerminalAttentionFinished)
	}
	if state == protocol.TerminalActivityIdle && a.reason == protocol.TerminalAttentionFinished {
		return false
	}
	if state == activityAttention {
		return a.setState(protocol.TerminalActivityIdle, protocol.TerminalAttentionNeedsInput)
	}
	return a.setState(state, "")
}

// clearAttention drops finished or needs-input attention, leaving the terminal idle.
func (a *activityTracker) clearAttention() bool {
	if a.reason == "" {
		return false
	}
	return a.setState(protocol.TerminalActivityIdle, "")
}

// interrupt handles a standalone Ctrl-C or Escape while working: agents such as Claude Code run no Stop hook when the user interrupts a turn, so the state goes back to unknown without finished attention.
func (a *activityTracker) interrupt() bool {
	if a.state != protocol.TerminalActivityWorking {
		return false
	}
	return a.setState("", "")
}

func (a *activityTracker) setState(state, reason string) bool {
	if state == a.state && reason == a.reason {
		return false
	}
	a.state, a.reason = state, reason
	a.changedAt = time.Now()
	return true
}

// snapshot returns the activity for TerminalInfo: nil while unknown.
func (a *activityTracker) snapshot() *protocol.TerminalActivity {
	if a.state == "" && a.reason == "" {
		return nil
	}
	return &protocol.TerminalActivity{State: a.state, AttentionReason: a.reason, ChangedAt: a.changedAt.UnixMilli()}
}

// hookStateToActivity maps a hook state to the tracker's input state, as Paseo's TERMINAL_ACTIVITY_STATE_MAP.
func hookStateToActivity(state string) (string, bool) {
	switch state {
	case protocol.HookActivityRunning:
		return protocol.TerminalActivityWorking, true
	case protocol.HookActivityIdle:
		return protocol.TerminalActivityIdle, true
	case protocol.HookActivityNeedsInput:
		return activityAttention, true
	}
	return "", false
}

// isInterruptInput reports input that is exactly Ctrl-C or Escape, excluding escape sequences and pasted content.
func isInterruptInput(data []byte) bool {
	return len(data) == 1 && (data[0] == 0x03 || data[0] == 0x1b)
}
