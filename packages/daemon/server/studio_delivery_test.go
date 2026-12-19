//go:build !js

package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm/kaji/packages/daemon/providers"
	"github.com/yldm/kaji/packages/protocol"
)

func TestStudioDeliveryAuthorization(t *testing.T) {
	o := StudioDelivery{Brief: "Local page", Objective: "Review", Criteria: "Valid page", Check: "test -s index.html", Output: filepath.Join(t.TempDir(), "output"), MaxTurns: 40, ApproveLocal: true}
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*StudioDelivery){
		func(v *StudioDelivery) { v.ApproveLocal = false },
		func(v *StudioDelivery) { v.MaxTurns = 0 },
		func(v *StudioDelivery) { v.MaxTurns = 41 },
		func(v *StudioDelivery) { v.Check = "   " },
		func(v *StudioDelivery) { v.Output = "." },
		func(v *StudioDelivery) { v.Criteria = "" },
	} {
		invalid := o
		change(&invalid)
		if err := invalid.validate(); err == nil {
			t.Fatal("accepted incomplete authorization")
		}
	}
	preflight := o
	preflight.Preflight = true
	if preflight.validate() == nil {
		t.Fatal("accepted simultaneous approval and preflight")
	}
	preflight.ApproveLocal = false
	if err := preflight.validate(); err != nil {
		t.Fatal(err)
	}
	existing := o
	existing.Output = t.TempDir()
	if _, err := DeliverStudio(t.Context(), existing, t.Logf); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing ledger: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := DeliverStudio(t.Context(), o, t.Logf); err == nil {
		t.Fatal("delivery without subscription login")
	}
	if _, err := os.Stat(o.Output); !os.IsNotExist(err) {
		t.Fatal("created output before authentication")
	}
}

func TestStudioDeliveryReservations(t *testing.T) {
	p := &studioSubscription{dir: t.TempDir(), limit: 1, log: t.Logf}
	for _, req := range []providers.TurnRequest{{Mode: "full-access"}, {Wrap: []string{"wrapper"}}} {
		if _, err := p.RunTurn(t.Context(), req, nil); err == nil || p.turns.Load() != 0 {
			t.Fatal("unrestricted request reached reservation")
		}
	}
	if err := os.WriteFile(filepath.Join(p.dir, "turn-01"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RunTurn(t.Context(), providers.TurnRequest{}, nil); !os.IsExist(err) {
		t.Fatalf("ledger collision: %v", err)
	}
	if _, err := p.RunTurn(t.Context(), providers.TurnRequest{}, nil); err == nil {
		t.Fatal("limit exceeded")
	}
	if _, err := os.Stat(filepath.Join(p.dir, "turn-02")); !os.IsNotExist(err) {
		t.Fatal("reserved excess turn")
	}
}

func TestStudioDeliveryReview(t *testing.T) {
	var o StudioDelivery
	exit := 0
	m := &protocol.StudioMission{Phase: "review", Stage: 5, Check: "test -s index.html", Evidence: &protocol.StudioEvidence{Checkpoint: "verified", ExitCode: &exit}}
	item := protocol.BotItem{Studio: m, Status: protocol.BotItemNeedsYou, Summary: "Local page ready"}
	if err := o.approveDelivery(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	exit = 1
	if o.approveDelivery(t.Context(), item) == nil {
		t.Fatal("accepted failing release")
	}
	exit = 0
	m.DecisionReason = "approval required"
	if o.approveDelivery(t.Context(), item) == nil {
		t.Fatal("accepted owner escalation")
	}
	m.ManagerEscalated = true
	m.ManagerID, m.Decision, m.Evidence.Tree = "lead", "escalate", "reviewed"
	calls := 0
	o.Review = func(context.Context, protocol.BotItem) error { calls++; return nil }
	if o.approveDelivery(t.Context(), item) == nil {
		t.Fatal("overrode release escalation")
	}
	m.Stage = 4
	exit = 1
	if o.approveDelivery(t.Context(), item) == nil || calls != 0 {
		t.Fatal("overrode failed check")
	}
	exit = 0
	m.Stage = 8
	m.Check = ""
	m.ManagerEscalated = false
	m.DecisionReason = "Studio: daily turn limit reached"
	if o.approveDelivery(t.Context(), item) == nil || calls != 0 {
		t.Fatal("system limit opened interactive approval")
	}
	m.Stage = 4
	m.Check = "test -s index.html"
	m.ManagerEscalated = true
	m.DecisionReason = "confirm acceptance scope"
	if err := o.approveDelivery(t.Context(), item); err != nil || calls != 1 {
		t.Fatalf("review: %v", err)
	}
	m.DecisionReason = ""
	if o.approveDelivery(t.Context(), item) == nil {
		t.Fatal("accepted unexpected gate")
	}
	m.Stage = 9
	m.Strategy = &protocol.StudioStrategy{Action: "propose"}
	m.StrategyUsed = true
	m.StrategyTree = "changed"
	if o.approveDelivery(t.Context(), item) == nil {
		t.Fatal("accepted strategy on a different tree")
	}
}
