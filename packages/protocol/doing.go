package protocol

import "time"

// AgentDoingKind says in one word what an agent does. It is an open string: a client shows a kind it does not know as plain work.
type AgentDoingKind string

const (
	// DoingThinking is a turn between tools: the model reasons or writes its reply.
	DoingThinking AgentDoingKind = "thinking"
	// DoingReading is reading or searching files and web pages.
	DoingReading AgentDoingKind = "reading"
	// DoingCoding is writing or editing files.
	DoingCoding AgentDoingKind = "coding"
	// DoingTesting is running tests.
	DoingTesting AgentDoingKind = "testing"
	// DoingCompiling is building or type-checking.
	DoingCompiling AgentDoingKind = "compiling"
	// DoingCommand is running any other shell command.
	DoingCommand AgentDoingKind = "command"
	// DoingTool is using any other tool.
	DoingTool AgentDoingKind = "tool"
	// DoingWaiting is waiting for the user, for other agents or subagents, for a lock, or for a usage limit to reset.
	DoingWaiting AgentDoingKind = "waiting"
	// DoingIdle is no turn running and nothing to wait for.
	DoingIdle AgentDoingKind = "idle"
	// DoingWorking is a running turn whose daemon does not say more.
	DoingWorking AgentDoingKind = "working"
)

// AgentDoing is what a running turn does now.
type AgentDoing struct {
	Kind AgentDoingKind `json:"kind"`
	// Detail is the command, file, search or tool behind Kind, on one short line.
	Detail string `json:"detail,omitempty"`
	// Since is when the agent began this, on the clock of its host.
	Since time.Time `json:"since"`
}

// DoingOf says what agent a does, from everything its snapshot tells: a prompt for the user comes before the tool that raised it, and an agent without a running turn waits or is idle.
func DoingOf(a AgentSnapshot) AgentDoingKind {
	switch {
	case a.Archived && !inTurn(a):
		return DoingIdle
	case AgentNeedsInput(a):
		return DoingWaiting
	case inTurn(a) && a.Doing != nil && a.Doing.Kind != "":
		return a.Doing.Kind
	case inTurn(a):
		return DoingWorking
	case a.WaitingOn != nil, hasRunningSubagent(a), a.Status == AgentStatusError && a.UsageLimit.WaitingForReset():
		return DoingWaiting
	}
	return DoingIdle
}
