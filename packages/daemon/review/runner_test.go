//go:build !js

package review

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// storeHost is the runner's host over the store alone, as the daemon's is without the push to clients.
type storeHost struct {
	st  *store.Store
	reg *providers.Registry
	mu  sync.Mutex
	// sent records the notes marked sent.
	sent []string
}

func (h *storeHost) ListReviewNotes(workspaceID string) ([]protocol.ReviewNote, error) {
	return h.st.ListReviewNotes(workspaceID)
}

func (h *storeHost) SaveSessionReviewNotes(workspaceID string, notes []protocol.ReviewNote) error {
	for _, n := range notes {
		if _, err := h.st.SaveReviewNote(n); err != nil {
			return err
		}
	}
	return nil
}

func (h *storeHost) MarkReviewNotesSent(workspaceID string, ids []string) error {
	notes, err := h.st.ListReviewNotes(workspaceID)
	if err != nil {
		return err
	}
	for _, n := range notes {
		if slices.Contains(ids, n.ID) {
			n.SentAt = time.Now().UTC()
			if _, err := h.st.SaveReviewNote(n); err != nil {
				return err
			}
		}
	}
	h.mu.Lock()
	h.sent = append(h.sent, ids...)
	h.mu.Unlock()
	return nil
}

func (h *storeHost) ProviderModes(ctx context.Context, provider string) []protocol.SessionMode {
	p, ok := h.reg.Get(provider)
	if !ok {
		return nil
	}
	return p.Snapshot(ctx).Modes
}

func (h *storeHost) ReviewUpdated(protocol.ReviewRun) {}

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

type reviewFixture struct {
	runner *Runner
	st     *store.Store
	am     *session.Manager
	host   *storeHost
	ws     protocol.Workspace
	target protocol.SessionSnapshot
}

// newReviewFixture starts a runner over a repository whose branch changed a.go, with an idle session to review; autoSend is the daemon's review.auto_send.
func newReviewFixture(t *testing.T, autoSend bool) *reviewFixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mock := providers.NewMockProvider()
	mock.StepDelay = 0
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(mock)
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	config := func() protocol.DaemonConfig {
		return protocol.DaemonConfig{DefaultProvider: mock.ID(), Review: protocol.ReviewConfig{AutoSend: autoSend}}
	}
	gitSvc := git.NewService()
	lib := prompts.NewLibrary(st, gitSvc, am, config)

	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", "-b", "main")
	writeFile(t, repo, "a.go", "package a\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-qm", "init")
	gitCmd(t, repo, "checkout", "-qb", "feat/total")
	writeFile(t, repo, "a.go", "package a\n\nfunc Total(xs []int) int {\n\treturn 0\n}\n")
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-review", Title: "Totals", Cwd: repo, Kind: protocol.WorkspaceKindDirectory, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	target, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: repo, Config: protocol.SessionConfig{Provider: mock.ID(), Model: "kaji-fast", Title: "Totals"}})
	if err != nil {
		t.Fatal(err)
	}
	host := &storeHost{st: st, reg: reg}
	runner := NewRunner(st, am, gitSvc, lib, config, host)
	runner.Start()
	t.Cleanup(runner.Close)
	return &reviewFixture{runner: runner, st: st, am: am, host: host, ws: ws, target: target}
}

// waitRun polls the store until the run leaves the running status and meets cond (nil: no more).
func (f *reviewFixture) waitRun(t *testing.T, id string, cond func(protocol.ReviewRun) bool) protocol.ReviewRun {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		run, ok, err := f.st.GetReviewRun(id)
		if err != nil || !ok {
			t.Fatalf("run %s: %v", id, err)
		}
		if run.Finished() && (cond == nil || cond(run)) {
			return run
		}
		time.Sleep(20 * time.Millisecond)
	}
	run, _, _ := f.st.GetReviewRun(id)
	t.Fatalf("run %s did not settle: %+v", id, run)
	return protocol.ReviewRun{}
}

func firstPrompt(t *testing.T, st *store.Store, sessionID string) string {
	t.Helper()
	rows, err := st.ListTimelinePrompts(sessionID)
	if err != nil || len(rows) == 0 {
		t.Fatalf("prompts of %s: %v (%d rows)", sessionID, err, len(rows))
	}
	return rows[0].Item.Text
}

// sessionMessage returns the text of the newest message another session sent to sessionID, which its timeline keeps as a session_message row.
func sessionMessage(t *testing.T, st *store.Store, sessionID string) string {
	t.Helper()
	rows, _, err := st.FetchTimelineTail(sessionID, 200, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if d := rows[i].Item.Detail; rows[i].Item.ToolName == "session_message" && d != nil {
			return d.Output
		}
	}
	t.Fatalf("%s got no message from another session", sessionID)
	return ""
}

// TestNoteOnFileTooLargeForTheDiff has a finding anchor to a line past the size the diff carries of a file, on either side.
func TestNoteOnFileTooLargeForTheDiff(t *testing.T) {
	f := newReviewFixture(t, false)
	ctx := context.Background()
	rows := strings.Repeat("0123456789abcdef\n", 40*1024)
	gitCmd(t, f.ws.Cwd, "checkout", "-q", "main")
	writeFile(t, f.ws.Cwd, "rows.txt", rows+"last\n")
	gitCmd(t, f.ws.Cwd, "add", "rows.txt")
	gitCmd(t, f.ws.Cwd, "commit", "-qm", "rows")
	gitCmd(t, f.ws.Cwd, "checkout", "-q", "feat/total")
	gitCmd(t, f.ws.Cwd, "merge", "-q", "--ff-only", "main")
	writeFile(t, f.ws.Cwd, "rows.txt", rows+"last, edited\n")

	res, err := f.runner.Request(ctx, protocol.ReviewRunRequest{SessionID: f.target.ID, Focus: "hang forever"}, RequestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for side, want := range map[protocol.ReviewNoteSide]string{protocol.ReviewNoteSideOld: "last", protocol.ReviewNoteSideNew: "last, edited"} {
		note, _, err := f.runner.AddNote(ctx, NoteInput{ReviewID: res.Run.ID, Path: "rows.txt", Side: side, StartLine: 40*1024 + 1, Body: "Keep the last row."})
		if err != nil || note.AnchorText != want {
			t.Errorf("note on the %s side is anchored to %q, want %q: %v", side, note.AnchorText, want, err)
		}
	}
}

func TestReviewRunLifecycle(t *testing.T) {
	f := newReviewFixture(t, false)
	ctx := context.Background()

	// The mock reviewer keeps working while its prompt says to hang, so the run stays running until it is stopped.
	res, err := f.runner.Request(ctx, protocol.ReviewRunRequest{SessionID: f.target.ID, Focus: "hang forever"}, RequestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	run := res.Run
	if res.Attached || run.Status != protocol.ReviewStatusRunning || run.Scope != protocol.ReviewScopeBranch || !slices.Equal(run.Checks, []string{protocol.ReviewDefaultCheck}) {
		t.Fatalf("run = %+v", res)
	}
	reviewer, ok := f.am.Get(run.ReviewerSessionID)
	if !ok || reviewer.ParentSessionID != f.target.ID || !protocol.IsReviewSession(reviewer) || reviewer.Mode != "plan" || reviewer.Provider != f.target.Provider {
		t.Fatalf("reviewer = %+v", reviewer)
	}
	prompt := firstPrompt(t, f.st, reviewer.ID)
	for _, want := range []string{`reviewId "` + run.ID + `"`, "### general (severity warning)", "Focus: hang forever", "- a.go (+", "changes of branch feat/total since it left main"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("reviewer prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "Only read:") {
		t.Fatal("a reviewer in the read-only mode was told not to edit")
	}

	// A second request while the review runs joins it.
	res2, err := f.runner.Request(ctx, protocol.ReviewRunRequest{SessionID: f.target.ID, Focus: "overflow"}, RequestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Attached || res2.Run.ID != run.ID || res2.Run.Requests != 2 || res2.Run.Focus != "hang forever; overflow" {
		t.Fatalf("attached = %+v", res2)
	}
	if _, err := f.runner.Request(ctx, protocol.ReviewRunRequest{SessionID: reviewer.ID}, RequestOptions{}); err == nil {
		t.Fatal("a reviewer's own work was put under review")
	}

	// An outside client names the review; its note anchors to the text of the new side's line.
	note, run, err := f.runner.AddNote(ctx, NoteInput{ReviewID: run.ID, Path: "a.go", StartLine: 3, Body: "Total ignores its input.", Severity: "error", Check: "general"})
	if err != nil {
		t.Fatal(err)
	}
	if note.StartLine != 2 || note.EndLine != 2 || note.AnchorText != "func Total(xs []int) int {" || note.AuthorSessionID != reviewer.ID || note.SessionID != f.target.ID || note.Severity != protocol.ReviewSeverityError || run.Findings != (protocol.ReviewFindings{Total: 1, Errors: 1}) {
		t.Fatalf("note = %+v, findings %+v", note, run.Findings)
	}
	// The reviewer may leave the review out; the check gives the severity.
	note2, _, err := f.runner.AddNote(ctx, NoteInput{Caller: reviewer.ID, Path: "a.go", StartLine: 4, EndLine: 4, Body: "Return the sum.", Check: "general"})
	if err != nil || note2.Severity != protocol.ReviewSeverityWarning || note2.ReviewID != run.ID {
		t.Fatalf("reviewer note = %+v, %v", note2, err)
	}
	for _, bad := range []NoteInput{
		{ReviewID: run.ID, Path: "a.go", StartLine: 40, Body: "past the end"},
		{ReviewID: run.ID, Path: "../outside.go", StartLine: 1, Body: "outside"},
		{ReviewID: run.ID, Path: "a.go", StartLine: 0, Body: "no line"},
		{ReviewID: run.ID, Path: "a.go", StartLine: 1, Body: "  "},
		{Caller: f.target.ID, ReviewID: run.ID, Path: "a.go", StartLine: 1, Body: "not the reviewer"},
	} {
		if _, _, err := f.runner.AddNote(ctx, bad); err == nil {
			t.Fatalf("note %+v was accepted", bad)
		}
	}
	notes, _ := f.st.ListReviewNotes(f.ws.ID)
	if len(notes) != 2 {
		t.Fatalf("%d notes stored", len(notes))
	}

	// The verdict waits for the reviewer's turn to end.
	if _, err := f.runner.Finish("", reviewer.ID, "Total is a stub.", "maybe"); err == nil {
		t.Fatal("an unknown verdict was accepted")
	}
	run, err = f.runner.Finish("", reviewer.ID, "Total is a stub.", protocol.ReviewVerdictChangesRequested)
	if err != nil || run.Status != protocol.ReviewStatusRunning || run.Verdict != protocol.ReviewVerdictChangesRequested {
		t.Fatalf("finish while working = %+v, %v", run, err)
	}
	if _, err := f.runner.Acknowledge(run.ID); err == nil {
		t.Fatal("a running review was dismissed")
	}
	if err := f.am.Abort(reviewer.ID); err != nil {
		t.Fatal(err)
	}
	run = f.waitRun(t, run.ID, nil)
	if run.Status != protocol.ReviewStatusDone || run.Verdict != protocol.ReviewVerdictChangesRequested || run.Summary != "Total is a stub." || !run.SentAt.IsZero() || run.SendPending {
		t.Fatalf("done run = %+v", run)
	}

	// Sending delivers the open findings to the reviewed session from the reviewer and marks them sent; dismissing archives the reviewer.
	run, err = f.runner.Send(ctx, run.ID)
	if err != nil || run.SentAt.IsZero() {
		t.Fatalf("send = %+v, %v", run, err)
	}
	msg := sessionMessage(t, f.st, f.target.ID)
	if !strings.Contains(msg, "Please address these review findings:") || !strings.Contains(msg, "a.go:3 (error, check general)") || !strings.Contains(msg, "Total ignores its input.") {
		t.Fatalf("findings message:\n%s", msg)
	}
	if len(f.host.sent) != 2 {
		t.Fatalf("marked sent: %v", f.host.sent)
	}
	run, err = f.runner.Acknowledge(run.ID)
	if err != nil || !run.Acknowledged {
		t.Fatalf("acknowledge = %+v, %v", run, err)
	}
	if reviewer, _ = f.am.Get(reviewer.ID); !reviewer.Archived {
		t.Fatal("the reviewer was not archived")
	}
	if _, _, err := f.runner.AddNote(ctx, NoteInput{ReviewID: run.ID, Path: "a.go", StartLine: 1, Body: "late"}); err == nil {
		t.Fatal("a closed review took a note")
	}
}

func TestReviewStoppedThenAutoSend(t *testing.T) {
	f := newReviewFixture(t, true)
	ctx := context.Background()

	// A reviewer that stops without finish_review leaves a stopped run, whose findings are not sent by themselves.
	res, err := f.runner.Request(ctx, protocol.ReviewRunRequest{SessionID: f.target.ID, Scope: protocol.ReviewScopeWorkingTree, Focus: "hang forever"}, RequestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Run.AutoSend {
		t.Fatal("review.auto_send was not applied")
	}
	if _, _, err := f.runner.AddNote(ctx, NoteInput{ReviewID: res.Run.ID, Path: "a.go", StartLine: 3, Body: "Unfinished."}); err != nil {
		t.Fatal(err)
	}
	if err := f.am.Abort(res.Run.ReviewerSessionID); err != nil {
		t.Fatal(err)
	}
	stopped := f.waitRun(t, res.Run.ID, nil)
	if stopped.Status != protocol.ReviewStatusStopped || stopped.SendPending || !stopped.SentAt.IsZero() {
		t.Fatalf("stopped run = %+v", stopped)
	}

	// A new review replaces the stopped one's card; once done, its findings go to the idle session by themselves.
	res, err = f.runner.Request(ctx, protocol.ReviewRunRequest{SessionID: f.target.ID, Focus: "hang forever"}, RequestOptions{})
	if err != nil || res.Attached {
		t.Fatalf("second review = %+v, %v", res, err)
	}
	if old, _, _ := f.st.GetReviewRun(stopped.ID); !old.Acknowledged {
		t.Fatal("the earlier review's card stayed open")
	}
	if _, _, err := f.runner.AddNote(ctx, NoteInput{ReviewID: res.Run.ID, Path: "a.go", StartLine: 4, Body: "Return the sum of xs."}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.Finish(res.Run.ID, "", "One finding.", protocol.ReviewVerdictChangesRequested); err != nil {
		t.Fatal(err)
	}
	if err := f.am.Abort(res.Run.ReviewerSessionID); err != nil {
		t.Fatal(err)
	}
	done := f.waitRun(t, res.Run.ID, func(r protocol.ReviewRun) bool { return !r.SentAt.IsZero() })
	if done.Status != protocol.ReviewStatusDone || done.SentAt.IsZero() || done.SendPending {
		t.Fatalf("auto-sent run = %+v", done)
	}
	msg := sessionMessage(t, f.st, f.target.ID)
	if !strings.Contains(msg, "Return the sum of xs.") || strings.Contains(msg, "Unfinished.") {
		t.Fatalf("auto-sent findings:\n%s", msg)
	}
}

func TestReviewTurnScope(t *testing.T) {
	f := newReviewFixture(t, false)
	if _, err := f.runner.Request(context.Background(), protocol.ReviewRunRequest{SessionID: f.target.ID, Scope: protocol.ReviewTurnScope("turn-missing")}, RequestOptions{}); err == nil || !strings.Contains(err.Error(), "no checkpoint") {
		t.Fatalf("missing turn: %v", err)
	}
	if _, err := f.runner.Request(context.Background(), protocol.ReviewRunRequest{SessionID: f.target.ID, Scope: "everything"}, RequestOptions{}); err == nil {
		t.Fatal("an unknown scope was accepted")
	}
}

func TestReviewLateVerdictAndModeClamp(t *testing.T) {
	f := newReviewFixture(t, false)
	ctx := context.Background()

	// A caller's mode ceiling clamps the reviewer's read-only mode, and the reviewer is then told not to edit.
	clamp := func(string) (string, error) { return "default", nil }
	res, err := f.runner.Request(ctx, protocol.ReviewRunRequest{SessionID: f.target.ID, Focus: "hang forever"}, RequestOptions{ClampMode: clamp})
	if err != nil {
		t.Fatal(err)
	}
	reviewer, _ := f.am.Get(res.Run.ReviewerSessionID)
	if reviewer.Mode != "default" || !strings.Contains(firstPrompt(t, f.st, reviewer.ID), "Only read:") {
		t.Fatalf("clamped reviewer = %+v", reviewer)
	}

	// A reviewer that stopped without a verdict and gives one later (after a restart or a message from the user) completes its run.
	if err := f.am.Abort(reviewer.ID); err != nil {
		t.Fatal(err)
	}
	if stopped := f.waitRun(t, res.Run.ID, nil); stopped.Status != protocol.ReviewStatusStopped {
		t.Fatalf("stopped run = %+v", stopped)
	}
	run, err := f.runner.Finish("", reviewer.ID, "Looks fine.", protocol.ReviewVerdictPass)
	if err != nil || run.Status != protocol.ReviewStatusDone || run.Verdict != protocol.ReviewVerdictPass {
		t.Fatalf("late verdict = %+v, %v", run, err)
	}
}

// TestNoteBelowRepositoryRoot has a reviewer in a folder of the repository name files from there or from the root. Notes name them from the root.
func TestNoteBelowRepositoryRoot(t *testing.T) {
	f := newReviewFixture(t, false)
	repo := f.ws.Cwd
	gitCmd(t, repo, "checkout", "-q", "main")
	writeFile(t, repo, "main.go", "package root\n")
	writeFile(t, repo, "sub/main.go", "package sub\n")
	writeFile(t, repo, "sub/other.go", "package sub // other\n")
	writeFile(t, repo, "sub/changed.go", "package sub // before\n")
	gitCmd(t, repo, "add", "main.go", "sub")
	gitCmd(t, repo, "commit", "-qm", "sub")
	gitCmd(t, repo, "checkout", "-q", "feat/total")
	gitCmd(t, repo, "merge", "-q", "--ff-only", "main")
	writeFile(t, repo, "sub/changed.go", "package sub // after\n")

	ctx, sub := context.Background(), filepath.Join(repo, "sub")
	ws, err := f.st.SaveWorkspace(protocol.Workspace{ID: "ws-sub", Title: "Sub", Cwd: sub, Kind: protocol.WorkspaceKindDirectory, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	target, err := f.am.Create(protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: sub, Config: protocol.SessionConfig{Provider: f.target.Provider, Model: "kaji-fast", Title: "Sub"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.runner.Request(ctx, protocol.ReviewRunRequest{SessionID: target.ID, Focus: "hang forever"}, RequestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, file, anchor string }{
		{"sub/other.go", "sub/other.go", "package sub // other"},
		{"other.go", "sub/other.go", "package sub // other"},
		{"changed.go", "sub/changed.go", "package sub // after"},
		{"main.go", "main.go", "package root"},
		{"sub/main.go", "sub/main.go", "package sub"},
	} {
		note, _, err := f.runner.AddNote(ctx, NoteInput{ReviewID: res.Run.ID, Path: c.path, StartLine: 1, Body: "Look."})
		if err != nil || note.File != c.file || note.AnchorText != c.anchor {
			t.Errorf("note on %s = %s %q, %v, want %s %q", c.path, note.File, note.AnchorText, err, c.file, c.anchor)
		}
	}
	if _, _, err := f.runner.AddNote(ctx, NoteInput{ReviewID: res.Run.ID, Path: "nosuch.go", StartLine: 1, Body: "Look."}); err == nil {
		t.Error("a note on a missing file was accepted")
	}
}
