//go:build !js

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReviewRPCs runs a review over the wire: the checks list, a run that pushes review.updated, a client note that cannot claim a reviewer's authorship, and the permissions of each request.
func TestReviewRPCs(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	updates := make(chan protocol.ReviewRun, 16)
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "review-rpcs"}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			var run protocol.ReviewRun
			if sm.Type == protocol.MsgReviewUpdatedEvent && json.Unmarshal(sm.Data, &run) == nil {
				updates <- run
			}
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".kaji", "checks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kaji", "checks", "docs.md"), []byte("---\nseverity: info\nglobs: \"*.md\"\n---\nKeep the docs current.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Review", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Writer"}})
	if err != nil || res.Session == nil {
		t.Fatalf("workspace: %+v %v", res, err)
	}
	wsID := res.Workspace.ID

	checks, err := cl.ReviewChecks(ctx, wsID)
	if err != nil || len(checks.Checks) != 2 || checks.Checks[0].Name != "docs" || checks.Checks[1].Name != protocol.ReviewDefaultCheck {
		t.Fatalf("checks = %+v, %v", checks, err)
	}

	started, err := cl.RunReview(ctx, protocol.ReviewRunRequest{SessionID: res.Session.ID, Scope: protocol.ReviewScopeWorkingTree, Focus: "hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case run := <-updates:
		if run.ID != started.Run.ID || run.Status != protocol.ReviewStatusRunning {
			t.Fatalf("pushed run = %+v", run)
		}
	case <-ctx.Done():
		t.Fatal("no review.updated event")
	}
	runs, err := cl.ListReviews(ctx, wsID)
	if err != nil || len(runs) != 1 || runs[0].ID != started.Run.ID {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	if _, err := cl.AcknowledgeReview(ctx, started.Run.ID); err == nil {
		t.Fatal("a running review was dismissed")
	}

	// A client's note keeps no reviewer authorship, even when it claims one.
	u, err := cl.UpsertReviewNotes(ctx, wsID, []protocol.ReviewNote{{File: "main.go", Body: "mine", ReviewID: started.Run.ID, AuthorSessionID: started.Run.ReviewerSessionID, Severity: protocol.ReviewSeverityError}})
	if err != nil || len(u.Notes) != 1 || u.Notes[0].AuthorSessionID != "" || u.Notes[0].ReviewID != "" || u.Notes[0].Severity != "" {
		t.Fatalf("client note = %+v, %v", u, err)
	}
	if err := cl.AbortSession(ctx, started.Run.ReviewerSessionID); err != nil {
		t.Fatal(err)
	}

	read := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead})
	write := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceWrite})
	for _, msg := range []string{protocol.MsgReviewListReq, protocol.MsgReviewChecksReq} {
		if !read.allowsInbound(msg) {
			t.Fatalf("workspace.read cannot %s", msg)
		}
	}
	for _, msg := range []string{protocol.MsgReviewRunReq, protocol.MsgReviewSendReq, protocol.MsgReviewAckReq} {
		if read.allowsInbound(msg) || !write.allowsInbound(msg) {
			t.Fatalf("%s is not a workspace.write request", msg)
		}
	}
	if !read.allowsOutbound(protocol.MsgReviewUpdatedEvent) {
		t.Fatal("workspace.read does not hear review.updated")
	}
}
