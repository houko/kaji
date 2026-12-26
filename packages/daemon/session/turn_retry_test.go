//go:build !js

package session

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// retryTry is what the agent does in one try of a turn.
type retryTry struct {
	say, tool   string
	err         error
	undelivered []string
}

var errOverloaded = errors.New("API Error: 529 Overloaded")

// retryProvider plays tries one after the other and repeats the last one.
type retryProvider struct {
	turnLimitProvider
	tries []retryTry
	reqs  []providers.TurnRequest
}

func (p *retryProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	try := p.tries[min(len(p.reqs), len(p.tries)-1)]
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	if try.tool != "" {
		sink.OnToolCallStart(try.tool, "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "make"})
		if !strings.HasPrefix(try.tool, "open") {
			sink.OnToolCallUpdate(try.tool, protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: "ok"})
		}
	}
	if try.say != "" {
		sink.OnAssistantDelta(try.say)
	}
	return providers.TurnResult{
		Persistence: &protocol.SessionPersistenceHandle{Provider: "limit-test", ProviderSessionID: "native-1"},
		Usage:       &protocol.SessionUsage{InputTokens: 100, OutputTokens: 10},
		Undelivered: try.undelivered,
	}, try.err
}

func (p *retryProvider) requests() []providers.TurnRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]providers.TurnRequest(nil), p.reqs...)
}

func newRetryManager(t *testing.T, retries int, tries ...retryTry) (*Manager, *retryProvider) {
	t.Helper()
	p := &retryProvider{tries: tries}
	mgr, _ := newRewindTestManager(t, p)
	mgr.retryWait = func(int) time.Duration { return time.Millisecond }
	mgr.SetLimitConfig(func() protocol.DaemonConfig { return protocol.DaemonConfig{TurnRetries: retries} })
	return mgr, p
}

func retryRows(t *testing.T, mgr *Manager, id string) (retries []protocol.TurnRetry, all []string) {
	t.Helper()
	for _, r := range activeRows(t, mgr, id) {
		if r.Item.Retry != nil {
			retries = append(retries, *r.Item.Retry)
		}
		text := string(r.Item.Type)
		if r.Item.Type == protocol.TimelineAssistantMessage {
			text += " " + r.Item.Text
		} else if r.Item.Type == protocol.TimelineToolCall {
			text += " " + string(r.Item.ToolStatus)
		}
		if r.Item.Streaming {
			text += " streaming"
		}
		all = append(all, text)
	}
	return retries, all
}

func TestTurnIsTriedAgainAfterPassingErrors(t *testing.T) {
	for _, c := range []struct {
		name    string
		tries   []retryTry
		prompts []string
		rows    []string
	}{
		{"nothing said yet: the prompt is sent again",
			[]retryTry{{err: errOverloaded}, {err: errOverloaded}, {say: "Done."}},
			[]string{"fix it", "fix it", "fix it"},
			[]string{"user_message", "notification", "notification", "assistant_message Done."}},
		{"cut off midway: the agent continues in rows of its own",
			[]retryTry{{say: "Working on", tool: "open-1", err: errors.New("stream disconnected before completion: error sending request")}, {say: "Done."}},
			[]string{"fix it", turnRetryPrompt},
			[]string{"user_message", "tool_call canceled", "assistant_message Working on", "notification", "assistant_message Done."}},
		{"a message the failed try did not take goes along until the agent answers",
			[]retryTry{{say: "Hm", err: errOverloaded, undelivered: []string{"and the tests"}}, {err: errOverloaded}, {say: "Done."}},
			[]string{"fix it", turnRetryPrompt + "\n\nand the tests", turnRetryPrompt + "\n\nand the tests"},
			[]string{"user_message", "assistant_message Hm", "notification", "notification", "assistant_message Done."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			mgr, p := newRetryManager(t, 5, c.tries...)
			ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})
			snap, _ := mgr.Get(ag.ID)
			if snap.Status != protocol.SessionStatusIdle || snap.LastError != "" || len(snap.QueuedMessages) != 0 {
				t.Fatalf("session = %s, error %q, queue %+v", snap.Status, snap.LastError, snap.QueuedMessages)
			}
			var prompts []string
			for i, r := range p.requests() {
				prompts = append(prompts, r.Prompt)
				if i > 0 && (r.Resume == nil || r.Resume.ProviderSessionID != "native-1" || r.TurnID != p.reqs[0].TurnID) {
					t.Errorf("try %d ran as turn %s in %+v", i+1, r.TurnID, r.Resume)
				}
			}
			if !reflect.DeepEqual(prompts, c.prompts) {
				t.Errorf("prompts = %q", prompts)
			}
			if _, rows := retryRows(t, mgr, ag.ID); !reflect.DeepEqual(rows, c.rows) {
				t.Errorf("rows = %q", rows)
			}
			if snap.Usage == nil || snap.Usage.InputTokens != 100*len(c.tries) || snap.Usage.OutputTokens != 10*len(c.tries) {
				t.Errorf("usage = %+v, want that of %d tries", snap.Usage, len(c.tries))
			}
		})
	}
}

func TestTurnIsNotTriedAgain(t *testing.T) {
	for _, c := range []struct {
		name    string
		retries int
		try     retryTry
		runs    int
	}{
		{"turned off", 0, retryTry{err: errOverloaded}, 1},
		{"a refused login", 5, retryTry{err: errors.New("Failed to authenticate. API Error: 401 Service unavailable")}, 1},
		{"no credit left", 5, retryTry{err: errors.New("API Error: 429 insufficient_quota")}, 1},
		{"a used-up account", 5, retryTry{err: &providers.UsageLimitError{Message: "You've hit your limit"}}, 1},
		{"a rate limit without a reset", 2, retryTry{err: &providers.UsageLimitError{Message: "API Error: 429 Too many requests"}}, 3},
		{"still down after the last try", 2, retryTry{err: errOverloaded}, 3},
		{"a step forward in every try", 1, retryTry{tool: "call", err: errOverloaded}, 1 + turnRetryTotal},
	} {
		t.Run(c.name, func(t *testing.T) {
			mgr, p := newRetryManager(t, c.retries, c.try)
			ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})
			snap, _ := mgr.Get(ag.ID)
			if snap.Status != protocol.SessionStatusError || snap.LastError != c.try.err.Error() {
				t.Errorf("session = %s, error %q", snap.Status, snap.LastError)
			}
			if n := len(p.requests()); n != c.runs {
				t.Errorf("ran %d times, want %d", n, c.runs)
			}
			if retries, _ := retryRows(t, mgr, ag.ID); len(retries) != c.runs-1 {
				t.Errorf("retry rows = %+v", retries)
			}
		})
	}
}

func TestWaitingToRetryKeepsTheSessionRunning(t *testing.T) {
	mgr, p := newRetryManager(t, 5, retryTry{err: errOverloaded}, retryTry{say: "Done."})
	mgr.retryWait = func(int) time.Duration { return time.Hour }
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Prompt: "fix it", Config: protocol.SessionConfig{Provider: "limit-test"}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var snap protocol.SessionSnapshot
	for {
		if snap, _ = mgr.Get(ag.ID); snap.Activity == protocol.ActivityWaiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session never waited: %+v", snap)
		}
		time.Sleep(time.Millisecond)
	}
	if snap.Status != protocol.SessionStatusRunning || snap.ActiveTurnID == "" || snap.AttentionRequired {
		t.Errorf("while waiting: status %s, turn %q, attention %v", snap.Status, snap.ActiveTurnID, snap.AttentionRequired)
	}
	la, _ := mgr.lookup(ag.ID)
	if !mgr.stallPaused(la, ag.ID) {
		t.Error("the wait counts as a stall")
	}
	retries, _ := retryRows(t, mgr, ag.ID)
	if want := (protocol.TurnRetry{Attempt: 1, Max: 5, WaitSeconds: 3600, Error: errOverloaded.Error()}); len(retries) != 1 || retries[0] != want {
		t.Errorf("retry rows = %+v", retries)
	}
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if snap, _ = mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.Activity != "" || len(p.requests()) != 1 {
		t.Errorf("after the stop: status %s, activity %q, %d tries", snap.Status, snap.Activity, len(p.requests()))
	}
}

func TestTurnRetryWaits(t *testing.T) {
	var got []time.Duration
	for i := range protocol.MaxTurnRetries {
		got = append(got, turnRetryWait(i+1))
	}
	want := []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 4 * time.Minute, 4 * time.Minute, 4 * time.Minute, 4 * time.Minute, 4 * time.Minute}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("waits = %v", got)
	}
}

func TestRowsOfLastTry(t *testing.T) {
	row := func(seq int64, retry *protocol.TurnRetry) protocol.TimelineRow {
		return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Retry: retry}}
	}
	if got := rowsOfLastTry([]protocol.TimelineRow{row(1, nil), row(2, &protocol.TurnRetry{}), row(3, nil), row(4, &protocol.TurnRetry{}), row(5, nil)}); len(got) != 1 || got[0].Sequence != 5 {
		t.Errorf("rows = %+v", got)
	}
	if got := rowsOfLastTry([]protocol.TimelineRow{row(1, nil)}); len(got) != 1 {
		t.Errorf("rows without a retry = %+v", got)
	}
}
