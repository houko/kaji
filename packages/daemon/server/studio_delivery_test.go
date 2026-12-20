//go:build !js

package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	m.Stage = protocol.StudioFinanceStage
	m.Strategy = &protocol.StudioStrategy{Action: "propose"}
	m.StrategyUsed = true
	m.StrategyTree = "changed"
	if o.approveDelivery(t.Context(), item) == nil {
		t.Fatal("accepted strategy on a different tree")
	}
}

func TestStudioDeliveryRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	provider := &companyProvider{peers: make(chan struct{}, 1)}
	dir := filepath.Join(t.TempDir(), "delivery")
	o := StudioDelivery{Output: dir, MaxTurns: 2, ApproveLocal: true, Brief: "Build a puzzle", Criteria: "Check all files", Objective: "Improve onboarding", Check: "test -f art && test -f game && test -f tests && test -f fixed"}
	if _, err := runDelivery(ctx, o, provider, t.Logf); err == nil {
		t.Fatal("expected an interruption at the manager gate")
	}
	paused, err := ReadDeliveryProgress(dir)
	if err != nil || paused.State != "paused" || paused.Turns != 2 || len(paused.Stages) != len(protocol.StudioCycle) || paused.Stages[0].Summary == "" || paused.Stages[0].Closed {
		t.Fatalf("missing pending work: %v %+v", err, paused)
	}
	o.Resume = true
	o.Brief, o.Objective, o.Criteria = "", "", ""
	if err := paused.validateResume(o); err == nil {
		t.Fatal("admitted an exhausted grant")
	}
	o.MaxTurns = 43
	if err := paused.validateResume(o); err == nil {
		t.Fatal("admitted over 40 new turns")
	}
	o.MaxTurns = 29
	trusted := o.Check
	o.Check = "false"
	if _, err := runDelivery(ctx, o, provider, t.Logf); err == nil || !strings.Contains(err.Error(), "check differs") {
		t.Fatalf("changed command: %v", err)
	}
	o.Check = trusted
	if current, err := ReadDeliveryProgress(dir); err != nil || current.Turns != 2 || current.State != "paused" {
		t.Fatal("rejected resume consumed work")
	}
	o.MaxTurns = 15
	if _, err := runDelivery(ctx, o, provider, t.Logf); err == nil {
		t.Fatal("expected a pause at engineering review")
	}
	checked, err := ReadDeliveryProgress(dir)
	if err != nil || checked.Turns != 15 || checked.Stages[3].Closed || checked.Stages[3].ExitCode == nil || *checked.Stages[3].ExitCode != 0 {
		t.Fatalf("missing checked engineering handoff: %v", err)
	}
	// The release is packaged at 21 turns. Operations closes at 27 after planning, three parallel departments, the lead review and the manager.
	for _, limit := range []int{24, 27} {
		o.MaxTurns = limit
		if _, err := runDelivery(ctx, o, provider, t.Logf); err == nil {
			t.Fatal("expected a pause before sign-off")
		}
		saved, err := ReadDeliveryProgress(dir)
		if err != nil || saved.State != "paused" || saved.Turns != limit || saved.Package.Commit == "" || saved.Package.Commit != saved.Stages[5].Checkpoint {
			t.Fatalf("missing release after %d turns: %v", limit, err)
		}
		if saved.Stages[protocol.StudioOperationsStage].Closed != (limit == 27) || saved.Stages[protocol.StudioFinanceStage].Closed || provider.plans.Load() != 0 {
			t.Fatal("incorrect sign-off or premature planning")
		}
		if saved.Stages[3].Checkpoint != checked.Stages[3].Checkpoint {
			t.Fatal("repeated engineering check after quota pause")
		}
		if saved.Stages[0].Checkpoint != paused.Stages[0].Checkpoint {
			t.Fatal("recreated the checked kickoff")
		}
		if limit == 24 {
			if err := os.Remove(saved.Package.Path); err != nil {
				t.Fatal(err)
			}
		}
	}
	o.MaxTurns = 30
	result, err := runDelivery(ctx, o, provider, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if result.Cycle != paused.Cycle || result.ProjectID != paused.ProjectID || result.State != "complete" || result.Stages[0].Summary != paused.Stages[0].Summary || result.Strategy == nil || result.Turns != 30 || provider.plans.Load() != 1 || provider.workers.Load() != 3 || provider.operations.Load() != 3 {
		t.Fatal("failed to resume original cycle")
	}
	if _, err := os.Stat(result.Package.Path); err != nil {
		t.Fatal("lost approved archive across restart")
	}
	if _, err := os.Stat(filepath.Join(dir, ".studio")); !os.IsNotExist(err) {
		t.Fatal("private workspace retained on success")
	}
	saved, err := ReadDeliveryProgress(dir)
	if err != nil || saved.State != "complete" || saved.validateResume(o) == nil || saved.Package.Commit != saved.Stages[5].Checkpoint {
		t.Fatal("completed delivery not final")
	}
}
