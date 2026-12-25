//go:build !js

package session

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// autoTestManager is a manager over the demo provider that records permission requests.
func autoTestManager(t *testing.T) (*Manager, chan protocol.SessionPermissionRequest) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	perms := make(chan protocol.SessionPermissionRequest, 4)
	unsub := mgr.Subscribe("auto-review-test", Listener{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			if ev.Type == protocol.StreamPermissionRequested && ev.Permission != nil {
				perms <- *ev.Permission
			}
		},
	})
	t.Cleanup(unsub)
	return mgr, perms
}

func createAutoSession(t *testing.T, mgr *Manager, prompt string) protocol.SessionSnapshot {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Config:      protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeAuto},
		Prompt:      prompt,
	})
	if err != nil {
		t.Fatal(err)
	}
	return ag
}

func waitAutoTurn(t *testing.T, mgr *Manager, sessionID string) protocol.WaitForFinishResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func autoReviewRows(t *testing.T, mgr *Manager, sessionID string) []protocol.AutoReview {
	t.Helper()
	tl, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	var out []protocol.AutoReview
	for _, r := range tl.Rows {
		if r.Item.Type == protocol.TimelineAutoReview && r.Item.AutoReview != nil {
			out = append(out, *r.Item.AutoReview)
		}
	}
	return out
}

func noPermission(t *testing.T, perms chan protocol.SessionPermissionRequest) {
	t.Helper()
	select {
	case p := <-perms:
		t.Fatalf("auto mode showed a permission card for %s %q", p.ToolName, p.Command)
	default:
	}
}

func TestAutoModeApprovesAllowlistedCommandWithoutReviewer(t *testing.T) {
	mgr, perms := autoTestManager(t)
	var calls atomic.Int32
	mgr.SetAutoReviewer(func(context.Context, autoreview.ModelRequest) (autoreview.ModelVerdict, error) {
		calls.Add(1)
		return autoreview.ModelVerdict{Decision: "block", Reason: "unexpected"}, nil
	})
	ag := createAutoSession(t, mgr, "Please run shell check with permission")
	res := waitAutoTurn(t, mgr, ag.ID)
	if res.Session.Status != protocol.SessionStatusIdle {
		t.Fatalf("status = %s (%s)", res.Session.Status, res.Session.LastError)
	}
	noPermission(t, perms)
	if calls.Load() != 0 {
		t.Fatalf("reviewer called %d times for git status", calls.Load())
	}
	if rows := autoReviewRows(t, mgr, ag.ID); len(rows) != 0 {
		t.Fatalf("static approvals add no timeline rows, got %+v", rows)
	}
}

func TestAutoModeBlockReturnsReasonToSession(t *testing.T) {
	mgr, perms := autoTestManager(t)
	reqs := make(chan autoreview.ModelRequest, 1)
	mgr.SetAutoReviewer(func(_ context.Context, req autoreview.ModelRequest) (autoreview.ModelVerdict, error) {
		reqs <- req
		return autoreview.ModelVerdict{Decision: "block", Reason: "Publishing was not requested; prepare the release notes instead."}, nil
	})
	ag := createAutoSession(t, mgr, "Get the package ready to publish")
	res := waitAutoTurn(t, mgr, ag.ID)
	noPermission(t, perms)
	got := <-reqs
	if !strings.Contains(got.Prompt, "npm publish --access public") || !strings.Contains(got.Prompt, "Get the package ready to publish") {
		t.Fatalf("review prompt lacks the action or the user's intent:\n%s", got.Prompt)
	}
	if got.Provider != "demo" {
		t.Fatalf("review request provider = %q, want the session's own", got.Provider)
	}
	if !strings.Contains(res.LastMessage, "Permission was denied") {
		t.Fatalf("session did not see the denial: %q", res.LastMessage)
	}
	tl, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	relayed := false
	for _, r := range tl.Rows {
		if r.Item.Type == protocol.TimelineToolCall && r.Item.Detail != nil && strings.Contains(r.Item.Detail.Output, "prepare the release notes instead") {
			relayed = true
		}
	}
	if !relayed {
		t.Fatal("the block reason was not returned to the session as its denial message")
	}
	rows := autoReviewRows(t, mgr, ag.ID)
	if len(rows) != 1 || rows[0].Decision != protocol.AutoReviewBlock || rows[0].Source != protocol.AutoReviewSourceModel || rows[0].Target != "npm publish --access public" {
		t.Fatalf("auto review rows = %+v", rows)
	}
}

func TestAutoModeReviewerFailureAsksWithOneNotice(t *testing.T) {
	mgr, perms := autoTestManager(t)
	mgr.SetAutoReviewer(func(context.Context, autoreview.ModelRequest) (autoreview.ModelVerdict, error) {
		return autoreview.ModelVerdict{}, errors.New("quota exhausted")
	})
	ag := createAutoSession(t, mgr, "Publish the package")
	answer := func(decision protocol.PermissionDecision) {
		t.Helper()
		select {
		case p := <-perms:
			if p.AutoReview == nil || p.AutoReview.Source != protocol.AutoReviewSourceUnavailable || p.AutoReview.Decision != protocol.AutoReviewAsk {
				t.Fatalf("permission card auto review = %+v, want unavailable ask", p.AutoReview)
			}
			if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: p.ID, Decision: decision}); err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("reviewer failure did not turn into a permission card")
		}
	}
	answer(protocol.PermissionAllowAlways)
	waitAutoTurn(t, mgr, ag.ID)

	// "Allow always" on the shell tool must not switch off review of the next command.
	var calls atomic.Int32
	mgr.SetAutoReviewer(func(context.Context, autoreview.ModelRequest) (autoreview.ModelVerdict, error) {
		calls.Add(1)
		return autoreview.ModelVerdict{}, context.DeadlineExceeded
	})
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Publish it again"}); err != nil {
		t.Fatal(err)
	}
	answer(protocol.PermissionAllowOnce)
	waitAutoTurn(t, mgr, ag.ID)
	if calls.Load() != 1 {
		t.Fatalf("reviewer calls after allow always = %d, want 1", calls.Load())
	}

	notices := 0
	for _, r := range autoReviewRows(t, mgr, ag.ID) {
		if r.Notice {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("unavailable notices = %d, want one per session", notices)
	}
}

func TestDefaultModeKeepsAllowAlways(t *testing.T) {
	mgr, perms := autoTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Config:      protocol.SessionConfig{Provider: "demo", Mode: "default"},
		Prompt:      "Publish the package",
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-perms:
		if p.AutoReview != nil {
			t.Fatalf("default mode attached an auto review: %+v", p.AutoReview)
		}
		if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: p.ID, Decision: protocol.PermissionAllowAlways}); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("default mode did not ask")
	}
	waitAutoTurn(t, mgr, ag.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Publish it again"}); err != nil {
		t.Fatal(err)
	}
	waitAutoTurn(t, mgr, ag.ID)
	noPermission(t, perms)
}
