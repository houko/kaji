//go:build !js

package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// loopNameRunes bounds the name a loop takes from its prompt.
const loopNameRunes = 60

// conditionMark starts the line a run's session ends its reply with once the schedule's condition holds.
const conditionMark = "CONDITION MET:"

// untilInstruction is the suffix of a run's prompt that asks its session to check the condition the schedule ends on.
func untilInstruction(sc protocol.Schedule) string {
	if sc.Until == "" {
		return ""
	}
	return "\n\n---\nThis is run " + strconv.Itoa(sc.RunCount+1) + " of a prompt that is sent again and again until this condition holds:\n" + sc.Until + "\n\nAt the end of this run, check whether it holds now, with a command or another real check where one exists. If it does, make the last line of your reply `" + conditionMark + " <the evidence in one short sentence>`. If it does not, or you cannot tell, do not write that line; the prompt comes again later."
}

// conditionMet reports whether a run's reply ends with the line that says the schedule's condition holds. Only the last line counts, so that a session quoting the instruction does not end the schedule.
func conditionMet(until, reply string) bool {
	if until == "" {
		return false
	}
	reply = strings.TrimSpace(reply)
	last := strings.Trim(reply[strings.LastIndexByte(reply, '\n')+1:], " \t`*_")
	evidence, ok := strings.CutPrefix(last, conditionMark)
	return ok && strings.Trim(evidence, " `*_") != "" && !strings.Contains(evidence, "<the evidence")
}

// StartLoop makes a schedule that prompts a session until it ends, and starts its first run at once. A session that is busy gets the first run as soon as a deferred run is tried again.
func (r *Runner) StartLoop(req protocol.LoopStartRequest) (protocol.Schedule, error) {
	switch {
	case strings.TrimSpace(req.SessionID) == "":
		return protocol.Schedule{}, errors.New("a loop needs a session")
	case strings.TrimSpace(req.Prompt) == "":
		return protocol.Schedule{}, errors.New("a loop needs a prompt")
	case req.EveryMs < 0 || req.MaxRuns < 0 || req.ForMs < 0:
		return protocol.Schedule{}, errors.New("the interval and the limits of a loop must not be negative")
	}
	sc := protocol.Schedule{Name: loopName(req.Prompt), Prompt: req.Prompt, TargetSessionID: req.SessionID, EveryMs: req.EveryMs, MaxRuns: req.MaxRuns, Until: req.Until}
	if sc.EveryMs == 0 {
		sc.EveryMs = protocol.DefaultLoopEvery.Milliseconds()
	}
	if req.ForMs > 0 {
		ends := r.now().UTC().Add(time.Duration(req.ForMs) * time.Millisecond)
		sc.ExpiresAt = &ends
	}
	if sc.MaxRuns == 0 && sc.ExpiresAt == nil {
		sc.MaxRuns = protocol.DefaultLoopRuns
	}
	saved, err := r.Create(sc)
	if err != nil {
		return saved, err
	}
	// Starting the loop is the user's own wish, so its first run does not yield to the message they sent a moment before.
	r.mu.Lock()
	delete(r.userInput, saved.TargetSessionID)
	r.mu.Unlock()
	if _, err := r.start(saved, false, true); err != nil {
		return saved, err
	}
	return r.Get(saved.ID)
}

// StopLoop ends a schedule that prompts a session. Its run history stays, and a run that is under way finishes.
func (r *Runner) StopLoop(id string) (protocol.Schedule, error) {
	sc, err := r.Get(id)
	if err != nil {
		return sc, err
	}
	if !sc.TargetsSession() {
		return sc, fmt.Errorf("schedule %q does not prompt a session", id)
	}
	r.complete(id)
	return r.Get(id)
}

// loopName is the first line of the prompt, shortened.
func loopName(prompt string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	if runes := []rune(strings.TrimSpace(line)); len(runes) > loopNameRunes {
		return strings.TrimSpace(string(runes[:loopNameRunes-1])) + "…"
	}
	return strings.TrimSpace(line)
}
