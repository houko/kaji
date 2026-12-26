//go:build !js

package providers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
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

// The frames are those of Claude Code 2.1.358 whose service refused every request with the status.
func TestClaudeFailedRequestFailsTheTurn(t *testing.T) {
	run := func(kind, text string, status int, isErr bool) (*recordingSink, error) {
		sink := newRecordingSink()
		s, turn := liveSession(sink)
		s.handle(map[string]any{"type": "assistant", "error": kind, "message": map[string]any{"id": "synthetic", "content": []any{map[string]any{"type": "text", "text": text}}}})
		s.handle(map[string]any{"type": "result", "subtype": "success", "is_error": isErr, "api_error_status": float64(status), "result": text})
		<-turn.done
		return sink, turn.err
	}
	for _, c := range []struct {
		kind, text string
		status     int
		passes     bool
	}{
		{"server_error", "API Error: 529 Overloaded. This is a server-side issue, usually temporary — try again in a moment.", 529, true},
		{"authentication_failed", "Failed to authenticate. API Error: 401 Unauthorized", 401, false},
		{"authentication_failed", "API Error: 403 Your organization has been disabled.", 403, false},
		{"billing_error", "Credit balance is too low", 400, false},
		{"model_not_found", "There's an issue with the selected model (claude-opus-5). It may not exist or you may not have access to it. Run --model to pick a different model.", 404, false},
		{"invalid_request", "Prompt is too long · the request is ~250000 tokens (limit 200000)", 400, false},
		{"unknown", "API Error: 400 messages: text content blocks must be non-empty", 400, false},
	} {
		sink, err := run(c.kind, c.text, c.status, true)
		if err == nil || err.Error() != c.text || IsPassingError(c.text) != c.passes {
			t.Errorf("%d %s: error = %v", c.status, c.kind, err)
		}
		if sink.assistant != "" {
			t.Errorf("%d %s: the failure was shown as the reply %q", c.status, c.kind, sink.assistant)
		}
	}
	if sink, err := run("unknown", "Something odd", 0, false); err != nil || sink.assistant != "Something odd" {
		t.Errorf("a turn that ended well: error %v, reply %q", err, sink.assistant)
	}
}

func TestClaudeOneShotSaysWhyItFailed(t *testing.T) {
	bin := exitAfter(t, nil, "", 1)
	writeScript(t, bin, "#!/bin/sh\necho '"+`{"type":"result","subtype":"success","is_error":true,"result":"Credit balance is too low"}`+"'\nexit 1\n")
	_, err := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(t.Context(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink())
	if err == nil || !strings.Contains(err.Error(), "Credit balance is too low") {
		t.Fatalf("err = %v", err)
	}
}
