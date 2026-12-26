//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	kajigit "github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// metadataFakeProvider answers metadata prompts with fixed JSON so daemon wiring can be tested without a real coding agent CLI.
type metadataFakeProvider struct{}

func (metadataFakeProvider) ID() string { return "fakemeta" }
func (metadataFakeProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "fakemeta", Label: "Fake Metadata", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "fakemeta", ID: "fake-small", Label: "Fake Small", IsDefault: true}},
	}
}
func (metadataFakeProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (metadataFakeProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (metadataFakeProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	reply := "Done."
	switch {
	case strings.Contains(req.Prompt, "Return JSON only with a single field 'message'."):
		reply = `{"message":"Expand readme usage notes"}`
	case strings.Contains(req.Prompt, "Write a pull request title and body"):
		reply = "Here you go:\n```json\n{\"title\":\"Add greeting helper\",\"body\":\"Adds a greeting helper.\"}\n```"
	case strings.Contains(req.Prompt, "Return JSON only with fields 'title' and 'branch'."):
		reply = `{"title":"Add greeting helper","branch":"feat/greeting-helper"}`
	case strings.Contains(req.Prompt, "<present-title>\nGreeting helper for the demo app\n") && strings.Contains(req.Prompt, "now a farewell"):
		reply = `{"title":"Farewell helper for the demo app"}`
	case strings.Contains(req.Prompt, "Return JSON only with a single field 'title'."):
		reply = `{"title":"Greeting helper for the demo app."}`
	case strings.Contains(req.Prompt, "Return JSON only with a single field 'prompt'."):
		reply = `{"prompt":"Expand the usage notes in @README.md."}`
	case strings.Contains(req.Prompt, "Return JSON only with a single field 'translations'."):
		reply = `{"translations":["挨拶を追加しました。"]}`
	case strings.Contains(req.Prompt, "Return JSON only with the fields 'ask' and 'recap'.") && strings.Contains(req.Prompt, "<beginning-of-the-session>\n[User] add a greeting"):
		reply = `{"ask":"A greeting\n for the demo app","recap":"I added the greeting\n and the farewell."}`
	}
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply}, nil
}

// A renamed branch whose status git could not read keeps the status the workspace had, rather than one that says nothing changed.
func TestAutoNameKeepsTheStatusGitCouldNotRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the failing git is a shell script")
	}
	repo := initRepo(t)
	runGitCmd(t, repo, "checkout", "-q", "-b", "kaji/greeting")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *\"status --porcelain\"*) exit 128 ;; esac\nexec \"%s\" \"$@\"\n", real)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.providers.Register(metadataFakeProvider{})
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.MetadataGeneration.Providers = []protocol.MetadataGenerationProvider{{Provider: "fakemeta"}}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.SaveWorkspace(protocol.Workspace{ID: "ws-named", Cwd: repo, Kind: protocol.WorkspaceKindWorktree, Branch: "kaji/greeting", CheckoutStatus: &protocol.CheckoutStatus{Cwd: repo, IsGitRepo: true, Dirty: true}}); err != nil {
		t.Fatal(err)
	}
	if err := d.autoNameWorkspace(context.Background(), workspaceAutoName{workspaceID: "ws-named", prompt: "Please add a greeting helper", placeholderBranch: "kaji/greeting"}); err != nil {
		t.Fatal(err)
	}
	ws, _, err := d.store.GetWorkspace("ws-named")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Branch != "feat/greeting-helper" || ws.CheckoutStatus == nil || !ws.CheckoutStatus.Dirty {
		t.Fatalf("branch %q, status %+v", ws.Branch, ws.CheckoutStatus)
	}
}

func TestMetadataGenerationDaemonFlows(t *testing.T) {
	t.Setenv("GIT_AUTHOR_NAME", "Kaji Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@kaji.dev")
	t.Setenv("GIT_COMMITTER_NAME", "Kaji Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@kaji.dev")

	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.providers.Register(metadataFakeProvider{})
	setProviders := func(list ...protocol.MetadataGenerationProvider) {
		t.Helper()
		if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.MetadataGeneration.Providers = list }); err != nil {
			t.Fatal(err)
		}
	}
	// Manual mode keeps the test from reaching any real CLI installed on the host.
	setProviders(protocol.MetadataGenerationProvider{Provider: "fakemeta"})

	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	repo := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(repo, "add", ".")
	git(repo, "commit", "-m", "initial")

	// 1. A worktree workspace created from a prompt gets an LLM title and branch.
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		CreateWorktree: true,
		InitialPrompt:  "Please add a greeting helper to the demo app",
		InitialSession: &protocol.SessionConfig{Provider: "fakemeta"},
	})
	if err != nil {
		t.Fatal(err)
	}
	placeholder := resp.Workspace.Branch
	if !strings.HasPrefix(placeholder, "kaji/") {
		t.Fatalf("expected a placeholder branch, got %q", placeholder)
	}
	wt := resp.Workspace.Cwd
	deadline := time.Now().Add(20 * time.Second)
	var ws protocol.Workspace
	for time.Now().Before(deadline) {
		ws, _, _ = d.store.GetWorkspace(resp.Workspace.ID)
		if ws.Branch == "feat/greeting-helper" && ws.Title == "Add greeting helper" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if ws.Branch != "feat/greeting-helper" || ws.Title != "Add greeting helper" {
		t.Fatalf("workspace not auto-named: title=%q branch=%q", ws.Title, ws.Branch)
	}
	if got := git(wt, "symbolic-ref", "--short", "HEAD"); got != "feat/greeting-helper" {
		t.Fatalf("worktree branch = %q", got)
	}

	// 2. Explicit drafting RPCs.
	if err := os.WriteFile(filepath.Join(wt, "README.md"), []byte("# Demo\n\nRun `go run .`\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, err := cl.GenerateCommitMessage(ctx, wt)
	if err != nil || msg != "Expand readme usage notes" {
		t.Fatalf("GenerateCommitMessage = %q, %v", msg, err)
	}

	improved, err := cl.ImprovePrompt(ctx, wt, "readme needs more usage, @README.md")
	if err != nil || improved != "Expand the usage notes in @README.md." {
		t.Fatalf("ImprovePrompt = %q, %v", improved, err)
	}

	// The translation of a reply is for the client that asked: the conversation keeps what the session said.
	translated, err := cl.TranslateReply(ctx, protocol.MetadataTranslateRequest{SessionID: resp.Session.ID, Text: "I added the greeting.\n\n```go\ngreet()\n```", Language: "ja"})
	if err != nil || translated != "挨拶を追加しました。\n\n```go\ngreet()\n```" {
		t.Fatalf("TranslateReply = %q, %v", translated, err)
	}
	// Asked for by itself, one that is in the reader's language comes back without the model, which would have changed it.
	const english = "I added the greeting to the command and wrote a test for it, which passes together with all the others."
	if kept, err := cl.TranslateReply(ctx, protocol.MetadataTranslateRequest{SessionID: resp.Session.ID, Text: english, Language: "en", Automatic: true}); err != nil || kept != english {
		t.Fatalf("an automatic translation into the same language = %q, %v", kept, err)
	}
	if _, err := cl.TranslateReply(ctx, protocol.MetadataTranslateRequest{SessionID: "no-such-session", Text: "Done.", Language: "ja"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("a translation for a session that does not exist: %v", err)
	}

	// 3. Committing with a blank message uses the generated one; with nothing staged it fails without a model call.
	if err := cl.Commit(ctx, wt, ""); err == nil || !strings.Contains(err.Error(), "nothing staged") {
		t.Fatalf("expected a nothing-staged error, got %v", err)
	}
	git(wt, "add", "README.md")
	if err := cl.Commit(ctx, wt, ""); err != nil {
		t.Fatal(err)
	}
	if got := git(wt, "log", "-1", "--format=%s"); got != "Expand readme usage notes" {
		t.Fatalf("commit subject = %q", got)
	}
	pr, err := cl.GeneratePullRequestText(ctx, wt, "main")
	if err != nil || pr.Title != "Add greeting helper" || pr.Body != "Adds a greeting helper." {
		t.Fatalf("GeneratePullRequestText = %+v, %v", pr, err)
	}

	// 4. With no usable model, drafting reports the failure and a blank commit falls back to placeholder text.
	setProviders(protocol.MetadataGenerationProvider{Provider: "not-installed"})
	if err := os.WriteFile(filepath.Join(wt, "notes.md"), []byte("notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(wt, "add", "notes.md")
	if _, err := cl.GenerateCommitMessage(ctx, wt); err == nil || !strings.Contains(err.Error(), "not-installed") {
		t.Fatalf("expected an unavailable-provider error, got %v", err)
	}
	if err := cl.Commit(ctx, wt, ""); err != nil {
		t.Fatal(err)
	}
	if got := git(wt, "log", "-1", "--format=%s"); got != "Update files" {
		t.Fatalf("fallback commit subject = %q", got)
	}

	// 5. A user-supplied title and branch are never replaced.
	setProviders(protocol.MetadataGenerationProvider{Provider: "fakemeta"})
	kept, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "My title",
		CreateWorktree: true,
		BranchName:     "feat/my-branch",
		InitialPrompt:  "Please add a greeting helper",
		InitialSession: &protocol.SessionConfig{Provider: "fakemeta"},
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	ws, _, _ = d.store.GetWorkspace(kept.Workspace.ID)
	if ws.Title != "My title" || ws.Branch != "feat/my-branch" {
		t.Fatalf("explicit names changed: title=%q branch=%q", ws.Title, ws.Branch)
	}

	// Both sessions' first turns pin git checkpoints in the repository; the daemon does not wait for a turn on Close, so the test does before its directories are removed.
	for _, ag := range []*protocol.SessionSnapshot{resp.Session, kept.Session} {
		if ag == nil {
			t.Fatal("a workspace created with an initial session returned none")
		}
		deadline := time.Now().Add(20 * time.Second)
		for {
			prompts, err := d.store.ListTimelinePrompts(ag.ID)
			settled := err == nil && len(prompts) > 0
			for _, row := range prompts {
				settled = settled && row.Item.EndCheckpointRef != ""
			}
			if snap, ok := d.sessions.Get(ag.ID); settled && ok && snap.Status == protocol.SessionStatusIdle {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("session %s did not finish its turn", ag.ID)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func TestRenamePlaceholderBranchPicksFreeSuffix(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@kaji.dev", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@kaji.dev")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("commit", "--allow-empty", "-m", "init")
	run("branch", "feat/taken")
	run("branch", "feat/taken-2")
	run("checkout", "-b", "kaji/placeholder-9")

	d := &Daemon{}
	d.git = kajigit.NewService()
	ctx := context.Background()
	got, err := d.renamePlaceholderBranch(ctx, repo, "kaji/placeholder-9", "feat/taken")
	if err != nil || got != "feat/taken-3" {
		t.Fatalf("rename = %q, %v", got, err)
	}
	if _, err := d.renamePlaceholderBranch(ctx, repo, "kaji/placeholder-9", "feat/other"); err == nil {
		t.Fatal("must not rename once the placeholder is no longer checked out")
	}
	if _, err := d.renamePlaceholderBranch(ctx, repo, "feat/taken-3", "Not Valid"); err == nil {
		t.Fatal("invalid generated names must be rejected")
	}
}
