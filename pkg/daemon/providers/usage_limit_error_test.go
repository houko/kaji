//go:build !js

package providers

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCodexTurnErrorUsageLimit(t *testing.T) {
	err := codexTurnError(map[string]any{"message": "You've hit your usage limit. Try again in 3 hours.", "codexErrorInfo": "usageLimitExceeded"})
	var limit *UsageLimitError
	if !errors.As(err, &limit) || limit.Message != "You've hit your usage limit. Try again in 3 hours." || !limit.ResetAt.IsZero() {
		t.Fatalf("usageLimitExceeded must become a UsageLimitError, got %#v", err)
	}
	if err := codexTurnError(map[string]any{"message": "context window exceeded", "codexErrorInfo": "contextWindowExceeded"}); err == nil || errors.As(err, &limit) {
		t.Fatalf("other failures stay plain errors, got %#v", err)
	}
	if err := codexTurnError("boom"); err == nil || err.Error() != "boom" {
		t.Fatalf("string errors pass through, got %v", err)
	}
	if err := codexTurnError(nil); err != nil {
		t.Fatalf("no error expected, got %v", err)
	}
}

func TestClaudeSessionReportsRejectedRateLimit(t *testing.T) {
	s := &claudeSession{}
	reset := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	weekly := reset.Add(24 * time.Hour)
	s.trackRateLimitRejection(map[string]any{"status": "rejected", "rateLimitType": "five_hour", "resetsAt": float64(reset.Unix())})
	s.trackRateLimitRejection(map[string]any{"status": "rejected", "rateLimitType": "seven_day", "resetsAt": float64(weekly.Unix())})
	s.trackRateLimitRejection(map[string]any{"status": "allowed", "rateLimitType": "seven_day"})

	turn := &claudeTurn{ctx: context.Background(), limitText: "You've hit your limit · resets 3pm"}
	err := s.usageLimitResult(turn, map[string]any{"type": "result", "is_error": true, "result": "You've hit your limit · resets 3pm"})
	var limit *UsageLimitError
	if !errors.As(err, &limit) || !limit.ResetAt.Equal(reset) {
		t.Fatalf("want a usage limit resetting with the still rejected window at %v, got %#v", reset, err)
	}

	if err := s.usageLimitResult(&claudeTurn{ctx: context.Background()}, map[string]any{"type": "result", "is_error": false}); err != nil {
		t.Fatalf("a successful result is no usage limit, got %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.usageLimitResult(&claudeTurn{ctx: canceled, limitText: "limit"}, map[string]any{"type": "result", "is_error": true}); err != nil {
		t.Fatalf("an interrupted turn reports its cancellation, got %v", err)
	}
	s.trackRateLimitRejection(map[string]any{"status": "allowed", "rateLimitType": "five_hour"})
	if err := s.usageLimitResult(&claudeTurn{ctx: context.Background()}, map[string]any{"type": "result", "is_error": true, "result": "error_max_turns"}); err != nil {
		t.Fatalf("an error result without a rate-limit signal stays as it was, got %v", err)
	}
}
