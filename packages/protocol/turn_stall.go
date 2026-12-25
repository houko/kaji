package protocol

import "fmt"

// Turn stall watchdog limits, in minutes of a running turn without progress events.
const (
	// DefaultTurnStallMinutes is longer than the harnesses' own 30-minute upstream-idle watchdogs, so a session gets the chance to recover first.
	DefaultTurnStallMinutes = 45
	// MaxTurnStallMinutes caps the limit at one day.
	MaxTurnStallMinutes = 1440
)

// ErrorCodeTurnStalled marks the timeline error row of a turn the stall watchdog stopped.
const ErrorCodeTurnStalled = "turn_stalled"

// TurnStall describes a turn the stall watchdog stopped; clients render it in their language instead of the row's English text.
type TurnStall struct {
	Minutes int `json:"minutes"`
	// InFlightTools names up to five tools that were still running when the turn was stopped.
	InFlightTools []string `json:"inFlightTools,omitempty"`
}

// ValidateTurnStallMinutes checks a stall limit; 0 disables the watchdog.
func ValidateTurnStallMinutes(minutes int) error {
	if minutes < 0 || minutes > MaxTurnStallMinutes {
		return fmt.Errorf("turn stall minutes must be between 0 and %d, got %d", MaxTurnStallMinutes, minutes)
	}
	return nil
}
