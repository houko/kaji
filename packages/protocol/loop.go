package protocol

import (
	"slices"
	"strings"
	"time"
)

// A loop sends a session the same prompt again and again until it ends. It is a schedule that prompts an existing session, so it takes a run slot, yields to a busy session and keeps to the session's limits like any other schedule. What makes it a loop is how it starts: at once, and never without an end.

// Loop RPC.
const (
	// MsgScheduleLoopStartReq takes a LoopStartRequest and returns the Schedule it made.
	MsgScheduleLoopStartReq  = "schedule.loop.start.request"
	MsgScheduleLoopStartResp = "schedule.loop.start.response"
	// MsgScheduleLoopStopReq takes a LoopStopRequest and returns the completed Schedule. A run that is under way finishes.
	MsgScheduleLoopStopReq  = "schedule.loop.stop.request"
	MsgScheduleLoopStopResp = "schedule.loop.stop.response"
)

// What a loop gets when nothing else is asked for.
const (
	DefaultLoopEvery = 10 * time.Minute
	DefaultLoopRuns  = 10
)

// LoopStartRequest starts a loop in a session. EveryMs 0 is DefaultLoopEvery. The loop ends at whichever comes first: MaxRuns runs, ForMs after now, or a run that finds Until to hold. Without MaxRuns and ForMs it ends after DefaultLoopRuns runs, since a condition alone may never hold.
type LoopStartRequest struct {
	SessionID string `json:"sessionId"`
	Prompt    string `json:"prompt"`
	EveryMs   int64  `json:"everyMs,omitempty"`
	MaxRuns   int    `json:"maxRuns,omitempty"`
	ForMs     int64  `json:"forMs,omitempty"`
	Until     string `json:"until,omitempty"`
}

// LoopStopRequest ends a loop.
type LoopStopRequest struct {
	ScheduleID string `json:"scheduleId"`
}

// Loops reports whether the schedule prompts session sessionID again and again and has not ended: its loops, and the heartbeats made elsewhere.
func (s Schedule) Loops(sessionID string) bool {
	return sessionID != "" && s.TargetSessionID == sessionID && !s.Completed && s.At == nil && !s.EventOnly()
}

// SessionLoops are the schedules that prompt session sessionID again and again, the oldest first.
func SessionLoops(list []Schedule, sessionID string) []Schedule {
	var out []Schedule
	for _, s := range list {
		if s.Loops(sessionID) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Schedule) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// ParseLoop reads what follows /loop: an optional interval such as 10m, then the prompt. The interval is 0 when none is given.
func ParseLoop(args string) (every time.Duration, prompt string) {
	args = strings.TrimSpace(args)
	first, rest, _ := strings.Cut(args, " ")
	if d, err := ParseEveryDuration(first); err == nil && strings.TrimSpace(rest) != "" {
		return d, strings.TrimSpace(rest)
	}
	return 0, args
}
