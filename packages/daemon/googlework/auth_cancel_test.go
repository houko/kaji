//go:build !js

package googlework

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Closing a flow cancels it and stops its listener, and either can be noticed first.
func TestClosedFlowIsCanceled(t *testing.T) {
	for range 50 {
		flow, err := Client{ID: "id", Secret: "secret"}.StartConnect(t.Context(), Access{Files: true})
		if err != nil {
			t.Fatal(err)
		}
		flow.Close()
		time.Sleep(time.Millisecond) // until the stopped listener is noticed too
		if _, err := flow.Wait(t.Context()); !errors.Is(err, context.Canceled) {
			t.Fatalf("closed flow: %v, want it canceled", err)
		}
	}
}
