package protocol

import "fmt"

// Limits of the guard that stops a turn repeating one tool call, in calls in a row with the same input and the same result.
const (
	// DefaultTurnRepeatCalls leaves room for an agent that retries a few times before it changes its approach.
	DefaultTurnRepeatCalls = 20
	// MinTurnRepeatCalls keeps a second try from ending a turn.
	MinTurnRepeatCalls = 3
	MaxTurnRepeatCalls = 1000
)

// ErrorCodeTurnRepeated marks the timeline error row of a turn that was stopped because it repeated one tool call.
const ErrorCodeTurnRepeated = "turn_repeated"

// TurnRepeat describes a turn that was stopped because it repeated one tool call. It is not a TurnLimit, since clients read a TurnLimit of a kind they do not know as a used-up budget; they show the English text of this row instead.
type TurnRepeat struct {
	Tool  string `json:"tool"`
	Calls int    `json:"calls"`
}

// ValidateTurnRepeatCalls checks how many identical calls in a row stop a turn; 0 disables the guard.
func ValidateTurnRepeatCalls(calls int) error {
	if calls != 0 && (calls < MinTurnRepeatCalls || calls > MaxTurnRepeatCalls) {
		return fmt.Errorf("turn repeat calls must be 0 or between %d and %d, got %d", MinTurnRepeatCalls, MaxTurnRepeatCalls, calls)
	}
	return nil
}
