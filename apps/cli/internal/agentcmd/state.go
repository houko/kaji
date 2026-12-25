//go:build !js

package agentcmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// stateWaiting is the state of an agent that ended its turn to wait for what starts its next one. The daemon calls it idle and says what it waits for beside that.
const stateWaiting = "waiting"

func agentState(a protocol.AgentSnapshot) string {
	if a.WaitingOn != nil {
		return stateWaiting
	}
	return string(a.Status)
}

// waitingLabel says what an agent that ended its turn waits for, "" when it does not wait.
func waitingLabel(w *protocol.AgentWaitingOn) string {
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
	count(len(w.AgentIDs), "agent", "agents")
	count(w.Subagents, "background subagent", "background subagents")
	if w.Lock != "" {
		parts = append(parts, "lock "+w.Lock)
	}
	return strings.Join(parts, ", ")
}

// turnElapsed is how long the running turn has taken, "" between turns.
func turnElapsed(a protocol.AgentSnapshot) string {
	if a.TurnStartedAt == nil {
		return ""
	}
	return max(time.Since(*a.TurnStartedAt), 0).Truncate(time.Second).String()
}

// failureReason says in one line why an agent's last turn failed, "" when it did not.
func failureReason(a protocol.AgentSnapshot) string {
	if a.Status != protocol.AgentStatusError {
		return ""
	}
	return cmdutil.OneLine(a.LastError, 120)
}

// doingLabel says what an agent does, with the command, file or tool behind it when detail is set.
func doingLabel(a protocol.AgentSnapshot, detail bool) string {
	kind := protocol.DoingOf(a)
	label := string(kind)
	switch kind {
	case protocol.DoingCoding:
		label = "writing code"
	case protocol.DoingTesting:
		label = "running tests"
	case protocol.DoingCommand:
		label = "running a command"
	case protocol.DoingTool:
		label = "using a tool"
	}
	if detail && a.Doing != nil && a.Doing.Kind == kind && a.Doing.Detail != "" {
		label += ": " + a.Doing.Detail
	}
	return label
}

// listedAgent is an agent as the list prints it for scripts: the snapshot only says what a running turn does, activity also when it waits or is idle.
type listedAgent struct {
	protocol.AgentSnapshot
	Activity protocol.AgentDoingKind `json:"activity"`
}
