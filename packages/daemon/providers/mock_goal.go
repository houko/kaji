//go:build !js

package providers

import (
	"regexp"
	"strconv"
	"strings"
)

// demoGoalDirective reads the turn number and objective from the directive of a goal turn (see session.goalDirective).
var demoGoalDirective = regexp.MustCompile(`^\[Goal\] Turn (\d+)[^\n]*\n\n([^\n]+)`)

// demoCondition reads the run number from the instruction of a schedule that ends on a condition (see schedule.untilInstruction).
var demoCondition = regexp.MustCompile(`(?m)^This is run (\d+) of a prompt that is sent again and again until this condition holds:$`)

// demoConditionMet reports whether the demo agent finds the condition of a repeated prompt to hold: from its second run on, so that a loop can be explored to its end.
func demoConditionMet(prompt string) bool {
	m := demoCondition.FindStringSubmatch(prompt)
	if m == nil {
		return false
	}
	run, _ := strconv.Atoi(m[1])
	return run >= 2
}

// demoGoal is a goal turn the demo agent received.
type demoGoal struct {
	turn      int
	objective string
}

func parseDemoGoal(prompt string) (demoGoal, bool) {
	m := demoGoalDirective.FindStringSubmatch(prompt)
	if m == nil {
		return demoGoal{}, false
	}
	turn, _ := strconv.Atoi(m[1])
	return demoGoal{turn: turn, objective: strings.TrimSpace(m[2])}, true
}

// verdict is the block the demo agent ends a goal turn with: a goal that needs a credential is blocked, and any other goal is verified complete on its third turn, so goal mode can be explored end to end.
func (g demoGoal) verdict() string {
	status, reason := "continue", "Made progress; the checks still have to run."
	switch {
	case strings.Contains(strings.ToLower(g.objective), "credential"):
		status, reason = "blocked", "I need the signing credential, which I am not permitted to read."
	case g.turn >= 3:
		status, reason = "complete", "Ran go test ./... and every package passed."
	}
	return "\n```json\n{\"goal_status\":\"" + status + "\",\"reason\":\"" + reason + "\"}\n```\n"
}
