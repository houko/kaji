//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// backupProvider fails with the error of the model it is asked for and answers otherwise.
type backupProvider struct {
	turnLimitProvider
	id    string
	modes []string
	fail  map[string]error
	say   map[string]string
	calls int

	mu   sync.Mutex
	reqs []providers.TurnRequest
}

func (p *backupProvider) ID() string { return p.id }

func (p *backupProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	entry := protocol.ProviderSnapshotEntry{Provider: p.id, Status: protocol.ProviderStatusReady, Enabled: true, ModelsComplete: true, Models: []protocol.AgentModelDefinition{
		{Provider: p.id, ID: "big", IsDefault: true, ThinkingOptions: []protocol.AgentSelectOption{{ID: "high"}}},
		{Provider: p.id, ID: "small"},
	}}
	for _, m := range p.modes {
		entry.Modes = append(entry.Modes, protocol.SessionMode{ID: m})
	}
	return entry
}

func (p *backupProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	for i := range p.calls {
		id := fmt.Sprintf("%s-%s-%d", p.id, req.Model, i)
		sink.OnToolCallStart(id, "Read", &protocol.ToolCallDetail{Command: id})
		sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, &protocol.ToolCallDetail{Command: id, Output: "ok"})
	}
	if say := p.say[req.Model]; say != "" {
		sink.OnAssistantDelta(say)
	} else if p.fail[req.Model] == nil {
		sink.OnAssistantDelta("Done by " + p.id + " " + req.Model)
	}
	return providers.TurnResult{Persistence: &protocol.SessionPersistenceHandle{Provider: p.id, ProviderSessionID: p.id + "-native"}}, p.fail[req.Model]
}

func (p *backupProvider) requests() []providers.TurnRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.reqs)
}

func newBackupManager(t *testing.T, list []protocol.BackupModel, provs ...providers.Provider) *Manager {
	t.Helper()
	mgr, _ := newRewindTestManager(t, provs...)
	mgr.retryWait = func(int) time.Duration { return time.Millisecond }
	mgr.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{TurnRetries: 5, BackupModels: list}
	})
	return mgr
}

func createBackupSession(t *testing.T, mgr *Manager, mode string) protocol.SessionSnapshot {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "own", Model: "big", ThinkingOption: "high", Mode: mode, Title: "Backup"}})
	if err != nil {
		t.Fatal(err)
	}
	sendAndWait(t, mgr, ag.ID, "fix it")
	return ag
}

func handovers(t *testing.T, mgr *Manager, id string) (out []string) {
	t.Helper()
	for _, r := range activeRows(t, mgr, id) {
		if h := r.Item.Handover; h != nil {
			out = append(out, r.Item.FromProvider+" "+h.FromModel+" > "+r.Item.ToProvider+" "+h.ToModel+": "+h.Error)
		}
	}
	return out
}

var (
	errRefused = errors.New("API Error: 401 invalid x-api-key")
	errUsedUp  = &providers.UsageLimitError{Message: "You've hit your limit"}
)

func TestBackupModelGoesOn(t *testing.T) {
	list := []protocol.BackupModel{{Provider: "own", Model: "big"}, {Provider: "own", Model: "small"}, {Provider: "gone", Model: "x"}, {Provider: "other", Model: "big"}}
	own := &backupProvider{id: "own", fail: map[string]error{"big": errRefused, "small": errUsedUp}}
	other := &backupProvider{id: "other", modes: []string{"default"}}
	mgr := newBackupManager(t, list, own, other)
	ag := createBackupSession(t, mgr, "")

	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusIdle || snap.LastError != "" || snap.AttentionReason == protocol.AttentionError || len(snap.QueuedMessages) != 0 {
		t.Fatalf("session = %s, error %q, attention %q, queue %+v", snap.Status, snap.LastError, snap.AttentionReason, snap.QueuedMessages)
	}
	if snap.Provider != "other" || snap.Model != "big" || snap.Persistence == nil || snap.Persistence.Provider != "other" {
		t.Fatalf("session runs on %s %s in %+v", snap.Provider, snap.Model, snap.Persistence)
	}
	if got := handovers(t, mgr, ag.ID); !slices.Equal(got, []string{"own big > own small: " + errRefused.Error(), "own small > other big: " + errUsedUp.Error()}) {
		t.Fatalf("handovers = %q", got)
	}
	users := 0
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineUserMessage {
			users++
		}
		if r.Item.Type == protocol.TimelineError || r.Item.Type == protocol.TimelineProviderSwitch {
			t.Errorf("unexpected row %s %q", r.Item.Type, r.Item.Text)
		}
	}
	if users != 1 {
		t.Errorf("the prompt shows %d times", users)
	}
	tries := own.requests()
	if len(tries) != 2 || tries[1].Model != "small" || tries[1].Prompt != "fix it" || tries[1].Resume == nil {
		t.Errorf("own tries = %+v", tries)
	}
	if last := other.requests(); len(last) != 1 || last[0].Resume != nil || !strings.HasSuffix(last[0].Prompt, "fix it") || !strings.Contains(last[0].Prompt, "[User] fix it") {
		t.Errorf("backup request = %+v", last)
	}

	// The next message stays with the model that works.
	sendAndWait(t, mgr, ag.ID, "thanks")
	if last := other.requests(); len(last) != 2 || last[1].Prompt != "thanks" {
		t.Errorf("next request = %+v", last)
	}
}

// A model that fails late in a long turn is replaced like one that fails at once.
func TestBackupModelGoesOnWithALongTurn(t *testing.T) {
	own := &backupProvider{id: "own", calls: 600, fail: map[string]error{"big": errUsedUp}}
	other := &backupProvider{id: "other", modes: []string{"default"}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "other", Model: "big"}}, own, other)
	ag := createBackupSession(t, mgr, "")
	if got := handovers(t, mgr, ag.ID); !slices.Equal(got, []string{"own big > other big: " + errUsedUp.Error()}) {
		snap, _ := mgr.Get(ag.ID)
		t.Fatalf("handovers = %q, session = %s, error %q", got, snap.Status, snap.LastError)
	}
}

func TestBackupModelContinuesStartedWork(t *testing.T) {
	own := &backupProvider{id: "own", say: map[string]string{"big": "Half of it"}, fail: map[string]error{"big": errOverloaded}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}}, own)
	ag := createBackupSession(t, mgr, "")
	reqs := own.requests()
	// The first try, three more and the backup.
	if len(reqs) != 2+backupAfterRetries {
		t.Fatalf("requests = %+v", reqs)
	}
	last := reqs[len(reqs)-1]
	if last.Model != "small" || last.Prompt != backupPrompt || last.Resume == nil || last.ThinkingOption != "" {
		t.Fatalf("backup request = %+v", last)
	}
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.LastAssistantText != "Done by own small" {
		t.Fatalf("session = %s %q", snap.Status, snap.LastAssistantText)
	}
}

func TestNoBackupModelGoesOn(t *testing.T) {
	small := []protocol.BackupModel{{Provider: "own", Model: "small"}}
	for _, c := range []struct {
		name string
		list []protocol.BackupModel
		err  error
		mode string
	}{
		{"none is set", nil, errRefused, ""},
		{"another model would fail the same way", small, errors.New("exit status 1: segmentation fault"), ""},
		{"the backup does not exist any more", []protocol.BackupModel{{Provider: "own", Model: "retired"}}, errRefused, ""},
		{"the backup does not know the permission mode", []protocol.BackupModel{{Provider: "other", Model: "big"}}, errRefused, "plan"},
	} {
		t.Run(c.name, func(t *testing.T) {
			own := &backupProvider{id: "own", modes: []string{"default", "plan"}, fail: map[string]error{"big": c.err}}
			other := &backupProvider{id: "other", modes: []string{"default", "full-access"}}
			mgr := newBackupManager(t, c.list, own, other)
			ag := createBackupSession(t, mgr, c.mode)
			snap, _ := mgr.Get(ag.ID)
			if snap.Status != protocol.SessionStatusError || snap.LastError != c.err.Error() || snap.Provider != "own" || snap.Model != "big" || len(other.requests()) != 0 || len(own.requests()) != 1 {
				t.Fatalf("session = %s %q on %s %s", snap.Status, snap.LastError, snap.Provider, snap.Model)
			}
		})
	}
}

// A session that asks before it acts must not go on with a provider that never asks.
func TestBackupModelKeepsThePermissionMode(t *testing.T) {
	bot := protocol.NSGoBotProviderID
	for _, c := range []struct {
		name, own, other, mode string
		modes                  []string
		goesOn                 bool
	}{
		{"asking, only full access", "own", "other", "default", []string{"full-access"}, false},
		{"no mode set, only full access", "own", "other", "", []string{"full-access"}, false},
		{"no mode set, only an agent's own full access", "own", "other", "", []string{"bypassPermissions", "yolo", "allowAll"}, false},
		{"no mode set, no modes known", "own", "other", "", nil, false},
		{"asking, OpenCode's names", "own", "other", "default", []string{"build", "plan"}, true},
		{"asking, Muse's names", "own", "other", "", []string{"onRequest", "denyUnmatched", "allowAll"}, true},
		{"full access on both", "own", "other", "full-access", []string{"default", "full-access"}, true},
		{"full access to a bot on another computer", "own", bot, "full-access", []string{"full-access"}, false},
		{"full access from a bot on another computer", bot, "other", "full-access", []string{"default", "full-access"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			own := &backupProvider{id: c.own, modes: []string{"default", "full-access"}, fail: map[string]error{"big": errRefused}}
			other := &backupProvider{id: c.other, modes: c.modes}
			mgr := newBackupManager(t, []protocol.BackupModel{{Provider: c.other, Model: "big"}}, own, other)
			ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: c.own, Model: "big", Mode: c.mode, Title: "Backup"}})
			if err != nil {
				t.Fatal(err)
			}
			sendAndWait(t, mgr, ag.ID, "fix it")
			if got := len(other.requests()) == 1; got != c.goesOn {
				t.Fatalf("the backup ran the turn: %v, want %v", got, c.goesOn)
			}
		})
	}
}

// When no backup can go on either, a session whose own model has a reset to wait for returns to it and waits.
func TestSessionReturnsToItsOwnModelToWait(t *testing.T) {
	reset := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	own := &backupProvider{id: "own", fail: map[string]error{"big": &providers.UsageLimitError{Message: "You've hit your limit", ResetAt: reset}}}
	other := &backupProvider{id: "other", modes: []string{"default"}, fail: map[string]error{"big": errRefused}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "other", Model: "big"}}, own, other)
	ag := createBackupSession(t, mgr, "")
	snap, _ := mgr.Get(ag.ID)
	if snap.Provider != "own" || snap.Model != "big" || snap.ThinkingOption != "high" || snap.Persistence == nil || snap.Persistence.Provider != "own" {
		t.Fatalf("session is on %s %s %s in %+v", snap.Provider, snap.Model, snap.ThinkingOption, snap.Persistence)
	}
	if snap.Status != protocol.SessionStatusError || !snap.UsageLimit.WaitingForReset() || !snap.UsageLimit.ResetAt.Equal(reset) || len(other.requests()) != 1 {
		t.Fatalf("session = %s, limit %+v", snap.Status, snap.UsageLimit)
	}
	// It goes on with the prompt no model answered.
	own.fail = nil
	if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: ag.ID, ResumeNow: true}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if reqs := own.requests(); len(reqs) != 2 || !strings.HasSuffix(reqs[1].Prompt, "fix it") {
		t.Fatalf("own requests = %+v", reqs)
	}
}

// A goal's turn that a backup model finishes stays the goal's turn.
func TestBackupModelFinishesAGoalTurn(t *testing.T) {
	own := &backupProvider{id: "own", fail: map[string]error{"big": errRefused}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}}, own)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "own", Model: "big", Title: "Goal"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "make it green", MaxTurns: 2}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		snap, _ := mgr.Get(ag.ID)
		if snap.Goal != nil && snap.Goal.Status != protocol.GoalActive && snap.Status == protocol.SessionStatusIdle {
			if snap.Goal.Turns != 2 || snap.Goal.Status != protocol.GoalBudgetLimited {
				t.Fatalf("goal = %+v", snap.Goal)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("goal did not end: %+v, session %s %q", snap.Goal, snap.Status, snap.LastError)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if reqs := own.requests(); len(reqs) != 3 || !strings.Contains(reqs[1].Prompt, "make it green") {
		t.Fatalf("requests = %d", len(reqs))
	}
	if got := handovers(t, mgr, ag.ID); len(got) != 1 {
		t.Fatalf("handovers = %q", got)
	}
}

// A turn the agent starts by itself has no prompt; when it fails, the prompt an earlier handover kept must not go out again.
func TestBackupModelForgetsTheWorkThatWentOn(t *testing.T) {
	own := &backupProvider{id: "own", fail: map[string]error{"big": errRefused}}
	other := &backupProvider{id: "other", modes: []string{"default"}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}, {Provider: "other", Model: "big"}}, own, other)
	ag := createBackupSession(t, mgr, "")
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.Model != "small" {
		t.Fatalf("session = %s on %s", snap.Status, snap.Model)
	}
	_, _, done, ok := mgr.startAutonomousTurn(ag.ID, "turn-own")
	if !ok {
		t.Fatal("an idle session must accept an autonomous turn")
	}
	done(providers.TurnResult{}, errRefused)
	waitTurnFinished(t, mgr, ag.ID)
	if reqs := other.requests(); len(reqs) != 0 {
		t.Fatalf("the finished work was sent again: %q", reqs[0].Prompt)
	}
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusError || snap.Model != "small" {
		t.Fatalf("session = %s on %s", snap.Status, snap.Model)
	}
}

// fullBackupProvider fails with a full context window and cannot compact.
type fullBackupProvider struct{ *backupProvider }

func (p fullBackupProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsCompaction: true}
}

func (p fullBackupProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	res, err := p.backupProvider.RunTurn(ctx, req, sink)
	res.Usage = &protocol.SessionUsage{ContextWindowMaxTokens: 100, ContextWindowUsed: 10}
	if err != nil {
		res.Usage.ContextWindowUsed = 95
	}
	return res, err
}

func (p fullBackupProvider) Compact(context.Context, providers.CompactRequest, providers.EventSink) (providers.TurnResult, error) {
	return providers.TurnResult{}, errRefused
}

// A turn another model goes on with is not over, so nothing is compacted in between.
func TestBackupModelGoesOnBeforeACompaction(t *testing.T) {
	own := fullBackupProvider{&backupProvider{id: "own", fail: map[string]error{"big": errRefused}}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}}, own)
	mgr.SetAutoCompactDefault(func() protocol.AutoCompactConfig {
		return protocol.AutoCompactConfig{Enabled: true, ThresholdPercent: 85}
	})
	ag := createBackupSession(t, mgr, "")
	snap, _ := mgr.Get(ag.ID)
	if reqs := own.requests(); len(reqs) != 2 || reqs[1].Model != "small" || snap.Status != protocol.SessionStatusIdle || len(snap.QueuedMessages) != 0 {
		t.Fatalf("session = %s %q, queue %q, %d requests", snap.Status, snap.LastError, queuedTexts(snap), len(reqs))
	}
}
