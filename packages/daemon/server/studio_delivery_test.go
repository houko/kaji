//go:build !js

package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	unlimited := o
	unlimited.Unlimited = true
	if unlimited.validate() == nil {
		t.Fatal("accepted a ceiling together with unlimited turns")
	}
	unlimited.MaxTurns = 0
	if err := unlimited.validate(); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"  ", "exit 0\x00", strings.Repeat("x", 4097)} {
		unlimited.DesignCheck = ""
		unlimited.QualityCheck = invalid
		if unlimited.validate() == nil {
			t.Fatal("accepted invalid quality check")
		}
		unlimited.QualityCheck = ""
		unlimited.DesignCheck = invalid
		if unlimited.validate() == nil {
			t.Fatal("accepted invalid design check")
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

type subscriptionPromptRecorder struct {
	providers.Provider
	prompt string
}

func (r *subscriptionPromptRecorder) RunTurn(_ context.Context, req providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	r.prompt = req.Prompt
	return providers.TurnResult{}, nil
}

func TestStudioSubscriptionCostScope(t *testing.T) {
	recorder := &subscriptionPromptRecorder{}
	p := &studioSubscription{Provider: recorder, dir: t.TempDir(), limit: 5, log: t.Logf}
	for _, label := range []string{"[Studio work ops]", "[Studio review]", "[Studio manager]", "[Studio work data]", "[Studio strategy]"} {
		const evidence = "No spending. 12 turns with zero or unknown cost."
		if _, err := p.RunTurn(t.Context(), providers.TurnRequest{Prompt: label + "\n" + evidence}, nil); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"authorized ChatGPT subscription", "do not block", "unknown", "external spending", "budget limits"} {
			if !strings.Contains(recorder.prompt, want) {
				t.Fatalf("%s missing %q", label, want)
			}
		}
		if !strings.HasPrefix(recorder.prompt, label+"\n") || !strings.HasSuffix(recorder.prompt, evidence) {
			t.Fatal("delivery changed the stage label or evidence")
		}
	}
}

func TestStudioUnlimitedReservations(t *testing.T) {
	dir := t.TempDir()
	p := &studioSubscription{dir: dir, unlimited: true, log: t.Logf}
	p.turns.Store(40)
	if err := os.WriteFile(filepath.Join(dir, "turn-41"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	// The existing marker must stop the call at reservation, not at an implicit ceiling.
	if _, err := p.RunTurn(t.Context(), providers.TurnRequest{}, nil); !os.IsExist(err) {
		t.Fatalf("41st reservation did not reach the ledger: %v", err)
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

func TestStudioUnlimitedDesignDelivery(t *testing.T) {
	provider := &companyProvider{peers: make(chan struct{}, 1), oversizedPlan: true, reportsOnly: true}
	o := StudioDelivery{
		Output: filepath.Join(t.TempDir(), "delivery"), ApproveLocal: true, Unlimited: true,
		Brief: "Build a puzzle", Objective: "Improve onboarding", Criteria: "Check all files",
		DesignCheck: "test -f fixed && test ! -e game && echo verified-design-assets",
		Check:       "test -f fixed && test -f art && test -f game && test -f tests",
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	result, err := runDelivery(ctx, o, provider, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	ops := result.Stages[protocol.StudioOperationsStage]
	if !ops.Closed || len(ops.Files) != 0 || ops.Summary == "" || provider.operations.Load() != 3 {
		t.Fatalf("expected three reports without release edits: %+v", ops)
	}
	if provider.planAttempts.Load() != 2 {
		t.Fatalf("expected exactly one plan correction, got %d planning attempts", provider.planAttempts.Load())
	}
	d := result.Stages[protocol.StudioDesignStage]
	if !d.Closed || d.ExitCode == nil || *d.ExitCode != 0 || d.Checkpoint == "" || provider.repairs.Load() != 1 || d.Repairs != 1 || len(d.PreviousChecks) != 1 || d.PreviousChecks[0].Passed || len(d.Files) == 0 || d.Turns == 0 {
		t.Fatalf("expected a repaired design handoff, got %+v", d)
	}
	saved, err := ReadDeliveryProgress(o.Output)
	if err != nil || saved.State != "complete" || !saved.Unlimited || saved.Limit != 0 || saved.Turns != result.Turns || saved.Package.Commit == "" {
		t.Fatalf("invalid unlimited delivery: %v", err)
	}
}

func TestStudioQualityDelivery(t *testing.T) {
	dir := t.TempDir()
	for i, name := range []string{"ready.png", "pickup.png"} {
		frame := image.NewGray(image.Rect(0, 0, 320, 240))
		frame.Pix[0] = byte(i)
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, frame); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	provider := &companyProvider{peers: make(chan struct{}, 1)}
	o := StudioDelivery{
		Output: filepath.Join(dir, "delivery"), ApproveLocal: true, Unlimited: true,
		Brief: "Build a puzzle", Objective: "Improve onboarding", Criteria: "Check all files",
		Check: "test -f art && test -f game && test -f tests",
		QualityCheck: fmt.Sprintf(`where=archive; if test -e .git; then where=checkout; fi
test -f game && test -f tests && cp '%s'/*.png "$KAJI_REVIEW_DIR/" && echo '{"playtest":"score advanced in '"$where"'","frames":["ready.png","pickup.png"]}' > "$KAJI_REVIEW_DIR/report.json"`, dir),
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	result, err := runDelivery(ctx, o, provider, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	d := result.Stages[protocol.StudioEngineeringStage]
	q := d.QualityRounds
	release := result.Stages[protocol.StudioReleaseStage].ReleaseTest
	data, err := os.ReadFile(result.Package.Path)
	if err != nil {
		t.Fatal(err)
	}
	if release == nil || release.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || release.Playtest != "score advanced in archive" {
		t.Fatalf("missing archive receipt: %+v", release)
	}
	if !d.Closed || d.Repairs != 1 || provider.critiques.Load() != 6 || len(q) != 2 || q[1].Playtest != "score advanced in checkout" || q[0].Tree == q[1].Tree || q[0].Verdicts[0].Fix != "increase contrast" || len(q[1].Verdicts) != 3 || result.Package.Commit == "" {
		t.Fatalf("expected full re-review and release after repair: %+v", d)
	}
}

func TestStudioQualityMissingEvidence(t *testing.T) {
	provider := &companyProvider{peers: make(chan struct{}, 1)}
	o := StudioDelivery{
		Output: filepath.Join(t.TempDir(), "delivery"), ApproveLocal: true, Unlimited: true,
		Brief: "Build a puzzle", Objective: "Improve onboarding", Criteria: "Check all files",
		Check: "test -f art && test -f game && test -f tests", QualityCheck: "true",
		Review: func(context.Context, protocol.BotItem) error { t.Fatal("offered manual bypass"); return nil },
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	for i := 1; i <= 2; i++ {
		result, err := runDelivery(ctx, o, provider, t.Logf)
		if err == nil || result.State != "paused" || result.Package.Commit != "" || provider.critiques.Load() != 0 || provider.repairs.Load() != 0 {
			t.Fatalf("missing evidence did not block the delivery: %v", err)
		}
		q := result.Stages[protocol.StudioEngineeringStage].QualityRounds
		if len(q) != i || !strings.Contains(q[i-1].Failure, "report.json") {
			t.Fatalf("missing review failure: %v", q)
		}
		o.Resume = true
		o.Brief, o.Objective, o.Criteria = "", "", ""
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
	o.DesignCheck = "exit 0"
	if _, err := runDelivery(ctx, o, provider, t.Logf); err == nil || !strings.Contains(err.Error(), "design check differs") {
		t.Fatalf("added design check on resume: %v", err)
	}
	o.DesignCheck = ""
	o.QualityCheck = "exit 0"
	if err := paused.validateResume(o); err == nil || !strings.Contains(err.Error(), "quality check differs") {
		t.Fatalf("added quality check on resume: %v", err)
	}
	o.QualityCheck = ""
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
