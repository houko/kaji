//go:build !js

package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDeliveryTurnPolicy(t *testing.T) {
	for _, args := range [][]string{{}, {"--max-turns", "3", "--unlimited"}} {
		cmd := newStudioCmd()
		cmd.SetArgs(append([]string{"deliver", "--output", t.TempDir(), "--check", "true", "--preflight"}, args...))
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "unlimited") {
			t.Fatalf("ambiguous grant %v: %v", args, err)
		}
	}
	if got := deliveryTurns(server.DeliveryResult{Turns: 42, Unlimited: true}); got != "42 turns (unlimited)" {
		t.Fatal(got)
	}
}

func TestDeliveryReviewer(t *testing.T) {
	item := protocol.BotItem{Studio: &protocol.StudioMission{Stage: 2, Room: "design", DecisionReason: "Confirm scope"}, Summary: "One page"}
	for _, answer := range []string{"", "accept 3", "yes\n", "accept 4\n", "accept 3\n"} {
		var output strings.Builder
		review := deliveryReviewer(strings.NewReader(answer), &output)
		err := review(t.Context(), item)
		if (err == nil) != (answer == "accept 3\n") || !strings.Contains(output.String(), "Confirm scope") || !strings.Contains(output.String(), "One page") {
			t.Fatalf("answer %q: %v", answer, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := deliveryReviewer(strings.NewReader("accept 3\n"), io.Discard)(ctx, item); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
