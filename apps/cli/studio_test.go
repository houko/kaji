//go:build !js

package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/yldm/kaji/packages/protocol"
)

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
