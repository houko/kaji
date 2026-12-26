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

// The frames are those of Claude Code 2.1.358 whose service answered every request with 529, and with 401.
func TestClaudeGivingUpOnTheServiceFailsTheTurn(t *testing.T) {
	const overloaded = "API Error: 529 Overloaded. This is a server-side issue, usually temporary — try again in a moment."
	run := func(kind, text string, status int) (*recordingSink, error) {
		sink := newRecordingSink()
		s, turn := liveSession(sink)
		s.handle(map[string]any{"type": "assistant", "error": kind, "message": map[string]any{"id": "synthetic", "content": []any{map[string]any{"type": "text", "text": text}}}})
		s.handle(map[string]any{"type": "result", "subtype": "success", "is_error": true, "api_error_status": float64(status), "terminal_reason": "api_error", "result": text})
		<-turn.done
		return sink, turn.err
	}
	sink, err := run("server_error", overloaded, 529)
	if err == nil || err.Error() != overloaded || !IsPassingError(err.Error()) {
		t.Errorf("error = %v", err)
	}
	if sink.assistant != "" {
		t.Errorf("the failure was shown as the reply %q", sink.assistant)
	}
	if sink, err = run("authentication_failed", "Failed to authenticate. API Error: 401 Unauthorized", 401); err != nil || sink.assistant == "" {
		t.Errorf("a refused login: error %v, reply %q", err, sink.assistant)
	}
}
