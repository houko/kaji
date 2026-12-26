//go:build !js

package session

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnsAreRecordedInTheUsageHistory(t *testing.T) {
	mgr := newLimitTestManager(t, &turnLimitProvider{}, protocol.DaemonConfig{})
	history := func() protocol.UsageHistoryRow {
		t.Helper()
		h, err := mgr.store.UsageHistory([]time.Time{time.Now().Add(-time.Hour)})
		if err != nil || len(h.Rows) != 1 {
			t.Fatalf("history = %+v, %v, want one row", h, err)
		}
		row := h.Rows[0]
		row.Start = time.Time{}
		return row
	}
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "cost:0.25,0.5"})
	want := protocol.UsageHistoryRow{Provider: "limit-test", Turns: 1, InputTokens: 100, OutputTokens: 50, CostUSD: 0.5}
	if got := history(); got != want {
		t.Fatalf("after the first turn: %+v, want %+v", got, want)
	}
	// The provider's cost counter goes on, so only what it grew by counts.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:0.75"})
	waitTurnFinished(t, mgr, ag.ID)
	want.Turns, want.InputTokens, want.OutputTokens, want.CostUSD = 2, 200, 100, 0.75
	if got := history(); got != want {
		t.Fatalf("after the second turn: %+v, want %+v", got, want)
	}
	// A stopped turn returns no usage, and counts with what it reported while it ran.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:1 hang"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if snap, _ := mgr.Get(ag.ID); snap.Usage != nil && snap.Usage.TotalCostUSD == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the turn never reported its usage")
		}
		time.Sleep(2 * time.Millisecond)
	}
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	want.Turns, want.InputTokens, want.OutputTokens, want.CostUSD = 3, 300, 150, 1
	if got := history(); got != want {
		t.Fatalf("after the stopped turn: %+v, want %+v", got, want)
	}
	if err := mgr.Delete(ag.ID); err != nil {
		t.Fatal(err)
	}
	if got := history(); got != want {
		t.Fatalf("after deleting the session: %+v, want %+v", got, want)
	}
}
