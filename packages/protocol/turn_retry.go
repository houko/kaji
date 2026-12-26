package protocol

import "fmt"

const (
	// DefaultTurnRetries is how often a turn that failed for a passing reason is tried again. The waits in between add up to about eight minutes.
	DefaultTurnRetries = 5
	// MaxTurnRetries keeps a service that stays down from holding a session for more than half an hour.
	MaxTurnRetries = 10
)

// TurnRetry details the warning row of a turn that failed for a passing reason, such as an overloaded service or a lost connection, and is tried again; clients render it in their language instead of the row's English text.
type TurnRetry struct {
	// Attempt counts from 1 to Max.
	Attempt     int `json:"attempt"`
	Max         int `json:"max"`
	WaitSeconds int `json:"waitSeconds"`
	// Error is what the agent reported.
	Error string `json:"error,omitempty"`
}

// Text is the English text of the row, which clients that do not know TurnRetry show.
func (r TurnRetry) Text() string {
	wait := fmt.Sprintf("%d s", r.WaitSeconds)
	if r.WaitSeconds >= 60 {
		wait = fmt.Sprintf("%d min", r.WaitSeconds/60)
	}
	return fmt.Sprintf("The model could not be reached. Trying again in %s (%d of %d): %s", wait, r.Attempt, r.Max, r.Error)
}

// ValidateTurnRetries checks a retry limit; 0 turns retries off.
func ValidateTurnRetries(n int) error {
	if n < 0 || n > MaxTurnRetries {
		return fmt.Errorf("turn retries must be between 0 and %d, got %d", MaxTurnRetries, n)
	}
	return nil
}
