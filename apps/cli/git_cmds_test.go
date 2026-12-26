//go:build !js

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scriptedSession runs a function of the test as its turn. It answers a request for a commit message or other metadata with meta, and fails it when that is empty.
type scriptedSession struct {
	meta    string
	mu      sync.Mutex
	turn    func(context.Context, providers.TurnRequest) error
	prompts []string
}

func (*scriptedSession) ID() string { return "gitscript" }
func (*scriptedSession) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "gitscript", Label: "Scripted", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "gitscript", ID: "script", Label: "Script", IsDefault: true}}}
}
func (*scriptedSession) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsMcpServers: true}
}
func (*scriptedSession) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (a *scriptedSession) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if strings.HasPrefix(r.SessionID, "metadata-") {
		a.mu.Lock()
		meta := a.meta
		a.mu.Unlock()
		if meta != "" {
			sink.OnAssistantDelta(meta)
			return providers.TurnResult{LastText: meta}, nil
		}
		return providers.TurnResult{}, errors.New("metadata turns are not scripted")
	}
	a.mu.Lock()
	a.prompts = append(a.prompts, r.Prompt)
	turn := a.turn
	a.mu.Unlock()
	if turn != nil {
		if err := turn(ctx, r); err != nil {
			return providers.TurnResult{}, err
		}
	}
	sink.OnAssistantDelta("Done.")
	return providers.TurnResult{LastText: "Done."}, nil
}

func (a *scriptedSession) script(turn func(context.Context, providers.TurnRequest) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.turn = turn
}

func (a *scriptedSession) got(text string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return strings.Contains(strings.Join(a.prompts, "\n"), text)
}

func startGitCLI(t *testing.T, provs ...providers.Provider) shipCLI {
	t.Helper()
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "Test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.com")
	}
	d, err := server.Start(server.Options{HomeDir: filepath.Join(t.TempDir(), "home"), ListenAddr: "127.0.0.1:0", Providers: append(provs, providers.NewMockProvider())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return shipCLI{t, d.Addr()}
}

// answerMetadata makes session the only model that writes commit messages and pull request text, with meta as its answer.
func answerMetadata(t *testing.T, c shipCLI, session *scriptedSession, meta string) {
	t.Helper()
	session.mu.Lock()
	session.meta = meta
	session.mu.Unlock()
	cl := client.New(client.Options{URL: "ws://" + c.addr + "/ws"}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.MetadataGeneration.Providers = []protocol.MetadataGenerationProvider{{Provider: session.ID()}}
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
}

// table is what a command prints for people.
func (c shipCLI) table(args ...string) string {
	c.t.Helper()
	out, err := runCLI(c.t, append([]string{"--host", c.addr, "-o", "table"}, args...)...)
	if err != nil {
		c.t.Fatalf("kaji %v: %v", args, err)
	}
	return out
}

func writeRepoFile(t *testing.T, repo, name, text string) {
	t.Helper()
	path := filepath.Join(repo, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newGitRepo returns a checkout of a local bare remote with one pushed commit on main.
func newGitRepo(t *testing.T) (repo, remote string) {
	t.Helper()
	remote = filepath.Join(t.TempDir(), "remote.git")
	repo = filepath.Join(t.TempDir(), "repo")
	testGit(t, t.TempDir(), "init", "-q", "--bare", "-b", "main", remote)
	testGit(t, t.TempDir(), "init", "-q", "-b", "main", repo)
	testGit(t, repo, "config", "core.autocrlf", "false")
	writeRepoFile(t, repo, "main.go", "package main\n\nfunc main() {}\n")
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-q", "-m", "Start")
	testGit(t, repo, "remote", "add", "origin", remote)
	testGit(t, repo, "push", "-q", "-u", "origin", "main")
	return repo, remote
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestCheckoutGitCLI(t *testing.T) {
	c := startGitCLI(t)
	repo, remote := newGitRepo(t)
	at := func(args ...string) []string { return append([]string{"checkout", "--cwd", repo}, args...) }
	var out map[string]any
	var st protocol.CheckoutStatus

	c.refused("not a git repository", "checkout", "--cwd", t.TempDir(), "status")
	c.refused("not a git repository", "checkout", "--cwd", t.TempDir(), "log")
	// The daemon runs in another directory, so a relative path has to reach it as an absolute one.
	t.Chdir(filepath.Dir(repo))
	c.run(&st, "checkout", "--cwd", filepath.Base(repo), "status")
	if st.Branch != "main" || st.Upstream != "origin/main" || st.Dirty {
		t.Fatalf("status = %+v", st)
	}

	c.run(&out, at("switch", "-c", "feat/x")...)
	if got := testGit(t, repo, "branch", "--show-current"); got != "feat/x" {
		t.Fatalf("on %q", got)
	}
	var branches []string
	c.run(&branches, at("branches")...)
	if strings.Join(branches, ",") != "feat/x,main" {
		t.Fatalf("branches = %v", branches)
	}
	// The folder above the checkout is no repository, and lists the ones below it.
	var folder protocol.FolderRepositories
	c.run(&folder, "checkout", "--cwd", filepath.Dir(repo), "repositories")
	if !slices.ContainsFunc(folder.Repositories, func(r protocol.FolderRepository) bool {
		return r.Path == filepath.Base(repo) && r.Status.Branch == "feat/x"
	}) {
		t.Fatalf("repositories = %+v", folder)
	}
	var check protocol.ValidateBranchResponse
	if c.run(&check, at("check-branch", "main")...); !check.Exists {
		t.Fatalf("check-branch main = %+v", check)
	}
	check = protocol.ValidateBranchResponse{}
	if c.run(&check, at("check-branch", "free")...); check.Exists {
		t.Fatalf("check-branch free = %+v", check)
	}
	c.refused("Invalid branch name", at("check-branch", "a..b")...)

	writeRepoFile(t, repo, "main.go", "package main\n\nfunc main() { println() }\n")
	writeRepoFile(t, repo, "new.txt", "new\n")
	c.refused("--all", at("stage")...)
	c.refused("--all", at("stage", "--all", "new.txt")...)
	c.refused("nosuch", at("stage", "nosuch")...)
	c.run(&out, at("stage", "new.txt")...)
	if got := testGit(t, repo, "diff", "--cached", "--name-only"); got != "new.txt" || out["staged"] != 1.0 || out["modified"] != 1.0 {
		t.Fatalf("staged %q, reported %v", got, out)
	}
	c.run(&out, at("unstage", "--all")...)
	if got := testGit(t, repo, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("still staged: %q", got)
	}

	// Without an answer nothing is discarded.
	c.refused("discard canceled", at("discard", "--all")...)
	c.refused("nosuch", at("discard", "--yes", "nosuch")...)
	c.run(&out, at("discard", "--yes", "new.txt")...)
	if got := testGit(t, repo, "status", "--porcelain"); got != "M main.go" {
		t.Fatalf("status after discarding new.txt: %q", got)
	}

	c.run(&out, at("stash", "push", "-m", "aside")...)
	if got := testGit(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("not stashed: %q", got)
	}
	c.run(&out, at("stash", "list")...)
	if !strings.Contains(out["output"].(string), "aside") {
		t.Fatalf("stash list = %v", out)
	}
	c.run(&out, at("stash", "pop")...)
	if testGit(t, repo, "stash", "list") != "" || testGit(t, repo, "status", "--porcelain") != "M main.go" {
		t.Fatal("the stash was not applied and dropped")
	}

	c.refused("--message", at("commit")...)
	c.refused("--message", at("commit", "--generate", "-m", "x")...)
	c.refused("no changes added to commit", at("commit", "-m", "nothing staged")...)
	var commit protocol.GitCommit
	c.run(&commit, at("commit", "-a", "-m", "Print a line")...)
	if commit.Hash != testGit(t, repo, "rev-parse", "HEAD") || commit.Subject != "Print a line" {
		t.Fatalf("commit = %+v", commit)
	}
	c.run(&out, at("push")...)
	if got := testGit(t, remote, "rev-parse", "feat/x"); got != commit.Hash {
		t.Fatalf("remote has %s, want %s", got, commit.Hash)
	}
	testGit(t, repo, "commit", "-q", "--amend", "-m", "Print one line")
	c.refused("PUSH_REJECTED", at("push")...)
	c.run(&out, at("push", "--force-with-lease")...)
	if got := testGit(t, remote, "rev-parse", "feat/x"); got != testGit(t, repo, "rev-parse", "HEAD") {
		t.Fatalf("remote still has %s", got)
	}

	// Somebody else moves main on the remote.
	other := filepath.Join(t.TempDir(), "other")
	testGit(t, t.TempDir(), "clone", "-q", remote, other)
	testGit(t, other, "commit", "-q", "--allow-empty", "-m", "Theirs")
	testGit(t, other, "push", "-q", "origin", "main")
	c.run(&out, at("switch", "main")...)
	c.refused("switch to main, which follows it", at("switch", "origin/main")...)
	c.refused("not a branch", at("switch", commit.Hash)...)
	var back struct {
		Branch string `json:"branch"`
	}
	if c.run(&back, at("switch", "-")...); back.Branch != "feat/x" {
		t.Fatalf("switch - went to %q", back.Branch)
	}
	c.run(&out, at("switch", "main")...)
	var log []protocol.GitCommit
	c.run(&log, at("log")...)
	if len(log) != 1 {
		t.Fatalf("log of main = %+v", log)
	}
	var fetched protocol.CheckoutFetchUpstreamResponse
	if c.run(&fetched, at("fetch")...); !fetched.Moved {
		t.Fatal("the fetch saw nothing new")
	}
	fetched = protocol.CheckoutFetchUpstreamResponse{}
	if c.run(&fetched, at("fetch")...); fetched.Moved || fetched.Skipped != protocol.FetchSkippedRecent {
		t.Fatalf("a second fetch = %+v", fetched)
	}
	if text := c.table(at("fetch")...); !strings.Contains(text, "Not fetched") {
		t.Fatalf("a second fetch prints %q", text)
	}
	st = protocol.CheckoutStatus{}
	if c.run(&st, at("status", "--fetch")...); st.Behind != 1 || st.Ahead != 0 {
		t.Fatalf("status = %+v", st)
	}
	c.run(&log, at("log", "--all")...)
	if len(log) != 3 {
		t.Fatalf("log --all = %+v", log)
	}
	whole := log
	log = nil
	c.run(&log, at("log", "--all", "--skip", "1", "--limit", "1")...)
	if len(log) != 1 || log[0].Hash != whole[1].Hash {
		t.Fatalf("second page = %+v", log)
	}
	c.refused("between 1 and 500", at("log", "--limit", "501")...)
	c.refused("negative", at("log", "--skip", "-1")...)
	c.run(&out, at("pull")...)
	if got := testGit(t, repo, "log", "-1", "--format=%s"); got != "Theirs" {
		t.Fatalf("after pull HEAD is %q", got)
	}
	testGit(t, repo, "commit", "-q", "--allow-empty", "-m", "Mine")
	testGit(t, other, "commit", "-q", "--allow-empty", "-m", "Theirs again")
	testGit(t, other, "push", "-q", "origin", "main")
	c.refused("", at("pull")...)
	c.run(&out, at("pull", "--rebase")...)
	if got := testGit(t, repo, "log", "-2", "--format=%s"); got != "Mine\nTheirs again" {
		t.Fatalf("after pull --rebase: %q", got)
	}

	text, err := runCLI(t, "--host", c.addr, "-o", "table", "checkout", "--cwd", repo, "status")
	if err != nil || !strings.Contains(text, "origin/main, 1 ahead, 0 behind") {
		t.Fatalf("status prints %q %v", text, err)
	}
	text, err = runCLI(t, "--host", c.addr, "-o", "table", "checkout", "--cwd", repo, "log", "--all")
	if err != nil || !strings.Contains(text, "HEAD -> main") || !strings.Contains(text, "remote: origin/feat/x") {
		t.Fatalf("log prints %q %v", text, err)
	}

	writeRepoFile(t, repo, "go.sum", "example.com v1 h1:x\n")
	text, err = runCLI(t, "--host", c.addr, "-o", "table", "checkout", "--cwd", repo, "diff")
	if err != nil || !strings.Contains(text, "go.sum (generated: lockfile)") {
		t.Fatalf("diff prints %q %v", text, err)
	}
	text, err = runCLI(t, "--host", c.addr, "-o", "table", "checkout", "--cwd", repo, "diff", "--patch", "--path", "go.sum")
	if err != nil || !strings.Contains(text, "+example.com v1 h1:x") {
		t.Fatalf("diff --patch prints %q %v", text, err)
	}
	c.run(&out, at("stage", "go.sum")...)
	if text := c.table(at("diff")...); !strings.Contains(text, "go.sum (staged)") {
		t.Fatalf("diff of a staged file prints %q", text)
	}
	c.refused("branch_base", at("diff", "--mode", "bogus")...)
	c.refused("base branch not found: nope", at("diff", "--mode", "branch_base", "--base", "nope")...)
	c.refused("no such file: nope", at("diff", "--path", "nope")...)
	writeRepoFile(t, repo, "sub/new.txt", "below\n")
	for _, dir := range []string{repo, filepath.Join(repo, "sub")} {
		if text := c.table("checkout", "--cwd", dir, "diff", "--patch", "--path", "./sub/new.txt"); !strings.Contains(text, "+below") {
			t.Fatalf("diff of ./sub/new.txt in %s prints %q", dir, text)
		}
	}
	c.refused("not a git repository", "checkout", "--cwd", t.TempDir(), "diff")
	c.refused("not a git repository", "checkout", "--cwd", t.TempDir(), "fetch")
}

// TestCheckoutMergeCLI merges into the base of the workspace and names it, as status does.
func TestCheckoutMergeCLI(t *testing.T) {
	c := startGitCLI(t)
	repo, _ := newGitRepo(t)
	testGit(t, repo, "branch", "develop")
	testGit(t, repo, "switch", "-q", "-c", "feat/x")
	writeRepoFile(t, repo, "x.txt", "x\n")
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-q", "-m", "x")
	runCLICapture(t, c.addr, "workspace", "create", "--path", repo)
	var all []protocol.Workspace
	c.run(&all, "workspace", "ls")
	c.run(&map[string]any{}, "workspace", "base", all[0].ID, "develop")
	var st protocol.CheckoutStatus
	if c.run(&st, "checkout", "--cwd", repo, "status"); st.BaseBranch != "develop" {
		t.Fatalf("status = %+v", st)
	}
	writeRepoFile(t, repo, "x.txt", "edited\n")
	c.refused("uncommitted changes", "checkout", "--cwd", repo, "merge")
	testGit(t, repo, "restore", "x.txt")
	if text := c.table("checkout", "--cwd", repo, "merge"); !strings.Contains(text, "Merged into develop in ") {
		t.Fatalf("merge prints %q", text)
	}
	if testGit(t, repo, "rev-parse", "develop") != testGit(t, repo, "rev-parse", "feat/x") {
		t.Fatal("develop did not get the work")
	}
}

// TestGenerateNeedsAModel checks that --generate commits and opens nothing when no model answers, where the desktop app's one-tap ship falls back to stock text.
func TestGenerateNeedsAModel(t *testing.T) {
	gh := installReviewGH(t)
	repo, _ := newShipRepo(t)
	session := &scriptedSession{}
	c := startGitCLI(t, session)
	answerMetadata(t, c, session, "")
	eventually(t, "the sign-in", func() bool {
		var info protocol.ForgeInfo
		c.run(&info, "forge", "info", "--cwd", repo)
		return !info.NeedsSignIn()
	})
	head := testGit(t, repo, "rev-parse", "HEAD")
	commit := []string{"checkout", "--cwd", repo, "commit", "--generate"}
	pr := []string{"pr", "create", "--generate", "--cwd", repo}
	c.refused("nothing staged", commit...)
	c.refused("not a git repository", "checkout", "--cwd", t.TempDir(), "commit", "--generate")
	writeRepoFile(t, repo, "new.txt", "new\n")
	testGit(t, repo, "add", "new.txt")
	c.refused("nothing committed", commit...)
	if testGit(t, repo, "rev-parse", "HEAD") != head || testGit(t, repo, "diff", "--cached", "--name-only") != "new.txt" {
		t.Fatal("a commit was made without a message")
	}
	c.refused("no pull request opened", pr...)
	if calls, _ := os.ReadFile(filepath.Join(gh, "calls")); strings.Contains(string(calls), "pr create") {
		t.Fatalf("a pull request was opened:\n%s", calls)
	}

	answerMetadata(t, c, session, `{"message":"Add new.txt"}`)
	hash := runCLICapture(t, c.addr, append(commit, "-o", "table", "-q")...)
	if got := testGit(t, repo, "log", "-1", "--format=%s"); got != "Add new.txt" {
		t.Fatalf("committed %q", got)
	}
	if head := testGit(t, repo, "rev-parse", "HEAD"); hash != head+"\n" {
		t.Errorf("commit -q printed %q, want %s", hash, head)
	}
	answerMetadata(t, c, session, `{"title":"Generated","body":"By a model."}`)
	c.run(&map[string]any{}, append(pr, "--title", "Mine")...)
	if calls, _ := os.ReadFile(filepath.Join(gh, "calls")); !strings.Contains(string(calls), "pr create --title Mine --body By a model.") {
		t.Fatalf("the pull request was not opened with the texts:\n%s", calls)
	}
}

// installReviewGH puts a gh first on PATH that records arguments and standard input, and knows pull request 7 and issue 3 of acme/rocket. A "signedout" file in the returned directory signs it out.
func installReviewGH(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	dir := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	script := `#!/bin/sh
dir="` + dir + `"
printf '%s\n' "$*" >> "$dir/calls"
pr='{"number":7,"title":"Rocket","body":"Flies","state":"OPEN","url":"https://github.com/acme/rocket/pull/7","headRefName":"work","baseRefName":"main"}'
case "$1 $2" in
"auth token")
	[ -e "$dir/signedout" ] && { echo "no oauth token found for github.com" >&2; exit 1; }
	echo token ;;
"api graphql")
	case "$*" in
	*"--input -"*)
		in=$(cat)
		printf '%s\n' "$in" >> "$dir/calls"
		case "$in" in
		*addPullRequestReview*) echo '{"data":{}}' ;;
		*pullRequest*) echo '{"data":{"repository":{"pullRequest":{"id":"PR_7"}}}}' ;;
		*) echo '{"data":{}}' ;;
		esac ;;
	*) echo '{"data":{"repository":{"pullRequest":{"number":7,"comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[{"id":"PRRT_1","isOutdated":true,"path":"a.go","line":4,"comments":{"nodes":[{"id":"C1","url":"u","body":"fix","createdAt":"2026-11-30T12:00:00Z","author":{"login":"ann"}}]}}]}}}}}' ;;
	esac ;;
"pr create") echo "https://github.com/acme/rocket/pull/7" ;;
"pr merge") ;;
"pr view")
	case "$3" in 8) echo "Could not resolve to a PullRequest" >&2; exit 1 ;; esac
	echo "$pr" ;;
"issue view") echo '{"number":3,"title":"Leak","body":"Fuel","state":"OPEN","url":"https://github.com/acme/rocket/issues/3","labels":[{"name":"bug"}]}' ;;
"repo view") echo '{"name":"rocket","owner":{"login":"acme"}}' ;;
"search repos") echo '[{"fullName":"acme/rocket","description":"Flies","url":"https://github.com/acme/rocket","stargazersCount":5}]' ;;
*) echo "[]" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func TestPullRequestCLI(t *testing.T) {
	gh := installReviewGH(t)
	repo, _ := newShipRepo(t)
	c := startGitCLI(t)
	calls := func() string {
		b, _ := os.ReadFile(filepath.Join(gh, "calls"))
		return string(b)
	}
	sent := func(want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(calls(), w) {
				t.Fatalf("gh was not asked for %q:\n%s", w, calls())
			}
		}
	}
	pr := func(args ...string) []string { return append(append([]string{"pr"}, args...), "--cwd", repo) }
	signedOut := filepath.Join(gh, "signedout")
	if err := os.WriteFile(signedOut, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		pr("create", "--title", "T", "--body", "B"),
		pr("reply", "7", "PRRT_1", "--body", "ok"),
		pr("resolve", "7", "PRRT_1"),
		pr("review", "7", "--approve"),
		{"checkout", "pr-merge", "7", "--cwd", repo},
		{"checkout", "auto-merge", "on", "7", "--cwd", repo},
		{"forge", "merge", "7", "--cwd", repo},
		{"forge", "auto-merge", "7", "--cwd", repo},
	} {
		c.refused("gh is not signed in to github.com; sign in with: gh auth login", args...)
	}
	if strings.Contains(calls(), "pr create") || strings.Contains(calls(), "pr merge") {
		t.Fatalf("a signed-out gh was asked to write:\n%s", calls())
	}
	var acc protocol.ForgeAccounts
	c.run(&acc, "forge", "accounts")
	if !acc.CLIInstalled || len(acc.Accounts) != 1 || acc.Accounts[0].SignedIn == nil || *acc.Accounts[0].SignedIn {
		t.Fatalf("accounts = %+v", acc)
	}
	if err := os.Remove(signedOut); err != nil {
		t.Fatal(err)
	}
	// The daemon trusts a missing sign-in for five seconds.
	eventually(t, "the sign-in", func() bool {
		var info protocol.ForgeInfo
		c.run(&info, "forge", "info", "--cwd", repo)
		return !info.NeedsSignIn()
	})

	c.refused("--generate", pr("create", "--title", "T")...)
	var created protocol.PullRequestInfo
	body := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(body, []byte("From a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.run(&created, pr("create", "--title", "Rocket", "--body-file", body, "--base", "main", "--draft")...)
	if created.Number != 7 {
		t.Fatalf("created = %+v", created)
	}
	sent("pr create --title Rocket --body From a file --base main --draft")

	text, err := runCLI(t, "--host", c.addr, "-o", "table", "pr", "timeline", "7", "--cwd", repo)
	if err != nil || !strings.Contains(text, "a.go:4 [unresolved, outdated] thread PRRT_1") {
		t.Fatalf("timeline prints %q %v", text, err)
	}
	var done map[string]any
	c.refused("empty", pr("reply", "7", "PRRT_1")...)
	c.refused("invalid pull request number", pr("reply", "x", "PRRT_1", "--body", "ok")...)
	c.run(&done, pr("reply", "7", "PRRT_1", "--body", "Fixed now")...)
	sent("addPullRequestReviewThreadReply", "Fixed now")
	c.run(&done, pr("resolve", "7", "PRRT_1")...)
	sent(" resolveReviewThread(")
	c.run(&done, pr("resolve", "7", "PRRT_1", "--reopen")...)
	sent("unresolveReviewThread(")

	c.refused("approve", pr("review", "7")...)
	c.refused("path:line", pr("review", "7", "--comment", "--inline", "a.go=x")...)
	c.refused("path:line=text", pr("review", "7", "--comment", "--inline", "a.go:3")...)
	c.refused("needs a summary", pr("review", "7", "--request-changes")...)
	c.run(&done, pr("review", "7", "--request-changes", "--body", "See below", "--inline", "a.go:4=Close = it", "--inline", "b.go:2-5=Split")...)
	sent("REQUEST_CHANGES", "See below", "Close = it", `"startLine":2`)
	if done["comments"] != 2.0 {
		t.Fatalf("review = %v", done)
	}
	c.run(&done, "checkout", "pr-merge", "7", "--cwd", repo, "--method", "rebase")
	sent("pr merge 7 --rebase")
	c.run(&done, "checkout", "auto-merge", "off", "7", "--cwd", repo)
	sent("pr merge 7 --disable-auto")
	c.run(&done, "forge", "auto-merge", "7", "--cwd", repo)
	sent("pr merge 7 --auto --squash")
	c.run(&done, "forge", "merge", "7", "--cwd", repo)
	sent("pr merge 7 --squash")

	var item protocol.ForgeItem
	c.run(&item, "forge", "show", "7", "--cwd", repo)
	if item.Kind != protocol.ForgeItemChangeRequest || item.Title != "Rocket" || item.HeadBranch != "work" {
		t.Fatalf("show 7 = %+v", item)
	}
	item = protocol.ForgeItem{}
	c.run(&item, "forge", "show", "--issue", "#3", "--cwd", repo)
	if item.Kind != protocol.ForgeItemIssue || len(item.Labels) != 1 {
		t.Fatalf("show --issue 3 = %+v", item)
	}
	c.refused("Could not resolve", "forge", "show", "8", "--cwd", repo)
	var repos []protocol.ForgeRepoSummary
	c.run(&repos, "forge", "repos", "rocket")
	if len(repos) != 1 || repos[0].FullName != "acme/rocket" {
		t.Fatalf("repos = %+v", repos)
	}
	c.refused("between 1 and 30", "forge", "repos", "rocket", "--limit", "31")

	// The practice session repeats its prompt, so it refers to the pull request named there.
	var refs []protocol.SessionPRRef
	if out := strings.TrimSpace(runCLICapture(t, c.addr, "pr", "refs")); out != "[]" {
		t.Fatalf("refs before any session = %s", out)
	}
	var run struct {
		SessionID string `json:"sessionId"`
	}
	c.run(&run, "run", "--provider", "demo", "--cwd", repo, "look at https://github.com/acme/rocket/pull/7 please")
	eventually(t, "the pull request reference", func() bool {
		c.run(&refs, "pr", "refs", "--session", run.SessionID)
		return len(refs) == 1
	})
	if refs[0].Number != 7 || refs[0].SessionID != run.SessionID {
		t.Fatalf("refs = %+v", refs)
	}
	c.refused("session not found", "pr", "refs", "--session", "nosuch")
}

type bearerTransport map[string]string

func (h bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// reviewAsSession leaves one finding and a verdict through the tools the daemon hands its reviewer.
func reviewAsSession(ctx context.Context, r providers.TurnRequest) error {
	for _, srv := range r.McpServers {
		if !strings.Contains(srv.URL, "/mcp/sessions") {
			continue
		}
		tr := &sdkmcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: bearerTransport(srv.Headers)}}
		session, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "reviewer", Version: "1"}, nil).Connect(ctx, tr, nil)
		if err != nil {
			return err
		}
		defer session.Close()
		for _, call := range []*sdkmcp.CallToolParams{
			{Name: "add_review_note", Arguments: map[string]any{"path": "main.go", "startLine": 3, "body": "Prints nothing", "severity": "warning"}},
			{Name: "finish_review", Arguments: map[string]any{"summary": "One finding", "verdict": "changes_requested"}},
		} {
			res, err := session.CallTool(ctx, call)
			if err != nil {
				return err
			}
			if res.IsError {
				b, _ := json.Marshal(res.Content)
				return errors.New(string(b))
			}
		}
		return nil
	}
	return errors.New("the reviewer got no Kaji tools")
}

func TestReviewNotesCLI(t *testing.T) {
	session := &scriptedSession{}
	c := startGitCLI(t, session)
	repo, _ := newGitRepo(t)
	var created []protocol.Workspace
	var ws protocol.Workspace
	out := runCLICapture(t, c.addr, "workspace", "create", "--path", repo)
	if json.Unmarshal([]byte(out), &ws) != nil || ws.ID == "" {
		c.run(&created, "workspace", "ls")
		ws = created[0]
	}
	testGit(t, repo, "switch", "-q", "-c", "work")
	writeRepoFile(t, repo, "main.go", "package main\n\nfunc main() { println() }\n")
	note := func(args ...string) []string {
		return append(append([]string{"review", "note"}, args...), "--workspace", ws.ID)
	}
	var n, old protocol.ReviewNote
	c.run(&n, note("add", "./main.go:3", "--body", "Say something")...)
	if n.File != "main.go" || n.StartLine != 2 || n.EndLine != 2 || n.AnchorText != "func main() { println() }" {
		t.Fatalf("note = %+v", n)
	}
	c.run(&old, note("add", "main.go:3", "--old", "--body", "Why remove this?")...)
	if !old.OnOldSide() || old.AnchorText != "func main() {}" {
		t.Fatalf("old note = %+v", old)
	}
	var full protocol.ReviewNote
	if c.run(&full, note("add", filepath.Join(repo, "main.go")+":3", "--body", "By its full path")...); full.File != "main.go" {
		t.Fatalf("note by an absolute path = %+v", full)
	}
	c.run(&map[string]any{}, note("rm", full.ID, "-y")...)
	c.refused("only 3 lines", note("add", "main.go:9", "--body", "x")...)
	c.refused("path:line", note("add", "main.go", "--body", "x")...)
	c.refused("empty", note("add", "main.go:1")...)
	c.refused("", note("add", "nosuch.go:1", "--body", "x")...)
	c.run(&n, note("edit", n.ID, "--body", "Say hello")...)
	if n.Body != "Say hello" {
		t.Fatalf("edited note = %+v", n)
	}
	// A note follows its line.
	writeRepoFile(t, repo, "main.go", "package main\n\n// main starts here.\nfunc main() { println() }\n")
	var notes []protocol.ReviewNote
	list := func(args ...string) []protocol.ReviewNote {
		t.Helper()
		notes = nil
		c.run(&notes, note(append([]string{"ls"}, args...)...)...)
		return notes
	}
	if l := list(); len(l) != 2 || l[0].StartLine != 3 || l[0].Outdated {
		t.Fatalf("notes = %+v", l)
	}
	var done map[string]any
	c.refused("note not found: nosuch", note("resolve", "nosuch")...)
	c.run(&done, note("resolve", strings.TrimPrefix(old.ID, "rn-"), old.ID)...)
	if ids, _ := done["notes"].([]any); len(ids) != 1 {
		t.Fatalf("a note named twice was resolved as %v", done)
	}
	if l := list(); len(l) != 1 || l[0].ID != n.ID {
		t.Fatalf("open notes = %+v", l)
	}
	if l := list("--all"); len(l) != 2 || !l[1].Resolved {
		t.Fatalf("all notes = %+v", l)
	}
	c.run(&done, note("reopen", old.ID)...)
	if len(list()) != 2 {
		t.Fatal("the note was not reopened")
	}

	var run struct {
		SessionID string `json:"sessionId"`
	}
	c.run(&run, "run", "--provider", "gitscript", "--workspace", ws.ID, "hello")
	c.refused("--session", note("send")...)
	c.run(&done, note("send", n.ID, "--session", run.SessionID)...)
	if l := list(); l[0].SentAt.IsZero() || !l[1].SentAt.IsZero() {
		t.Fatalf("sent state = %+v", l)
	}
	eventually(t, "the notes to reach the session", func() bool { return session.got("`main.go:4`: Say hello") })
	c.run(&done, "wait", run.SessionID, "--timeout", "30s")
	c.run(&done, note("rm", old.ID)...)
	c.refused("delete canceled", note("rm", "--all")...)
	c.run(&done, note("rm", "--all", "--yes")...)
	if l := list("--all"); len(l) != 0 {
		t.Fatalf("notes left = %+v", l)
	}
	c.refused("no open notes", note("send", "--session", run.SessionID)...)

	session.script(func(ctx context.Context, r providers.TurnRequest) error {
		err := reviewAsSession(ctx, r)
		if err != nil {
			t.Errorf("reviewer: %v", err)
		}
		return err
	})
	var res struct {
		Run      protocol.ReviewRun    `json:"run"`
		Findings []protocol.ReviewNote `json:"findings"`
	}
	c.run(&res, "review", "--session", run.SessionID, "--scope", "working_tree", "--wait", "--wait-timeout", "60s")
	session.script(nil)
	if res.Run.Verdict != protocol.ReviewVerdictChangesRequested || len(res.Findings) != 1 {
		t.Fatalf("review = %+v", res)
	}
	id := res.Run.ID
	c.refused("nosuch", "review", "send", "nosuch")
	c.refused("nosuch", "review", "ack", "nosuch")
	var sent protocol.ReviewRun
	c.run(&sent, "review", "send", id)
	eventually(t, "the finding to reach the session", func() bool { return session.got("Prints nothing") })
	c.run(&sent, "review", "ack", id)
	var runs []protocol.ReviewRun
	c.run(&runs, "review", "ls", "--workspace", ws.ID)
	if len(runs) != 1 || runs[0].ID != id || !runs[0].Acknowledged || runs[0].SentAt.IsZero() {
		t.Fatalf("reviews = %+v", runs)
	}
}

func TestWorkspaceGitCLI(t *testing.T) {
	session := &scriptedSession{}
	c := startGitCLI(t, session)
	repo, _ := newGitRepo(t)
	writeRepoFile(t, repo, ".gitignore", ".env\n")
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-q", "-m", "Ignore .env")
	testGit(t, repo, "branch", "develop")
	var projects []protocol.Project
	c.run(&projects, "project", "create", repo)
	runCLICapture(t, c.addr, "workspace", "create", "--project", projects[0].ID, "--isolation", "worktree", "--new-branch", "feat/x")
	find := func() protocol.Workspace {
		t.Helper()
		var list []protocol.Workspace
		c.run(&list, "workspace", "ls", "--all")
		for _, w := range list {
			if w.Branch == "feat/x" {
				return w
			}
		}
		t.Fatalf("no workspace on feat/x: %+v", list)
		return protocol.Workspace{}
	}
	ws := find()

	c.refused("branch not found", "workspace", "base", ws.ID, "nosuch")
	c.refused("workspace not found", "workspace", "base", "nosuch", "main")
	c.run(&ws, "workspace", "base", ws.ID, "develop")
	if got := find().BaseBranch; got != "develop" {
		t.Fatalf("base = %q", got)
	}

	var insp protocol.WorkspaceArchiveInspection
	if c.run(&insp, "workspace", "archive", ws.ID, "--dry-run"); insp.LocalFiles.Risky() {
		t.Fatalf("archive --dry-run = %+v", insp)
	}
	writeRepoFile(t, ws.Cwd, ".env", "PORT=1\n")
	if c.run(&insp, "workspace", "archive", ws.ID, "--dry-run"); insp.LocalFiles.Total != 1 || insp.LocalFiles.Unsaved[0] != ".env" {
		t.Fatalf("archive --dry-run = %+v", insp)
	}
	c.refused("nosuch", "workspace", "archive", "nosuch", "--dry-run")
	if err := os.Remove(filepath.Join(ws.Cwd, ".env")); err != nil {
		t.Fatal(err)
	}

	for _, text := range []string{"one\n", "two\n"} {
		writeRepoFile(t, ws.Cwd, "a.txt", text)
		testGit(t, ws.Cwd, "add", "-A")
		testGit(t, ws.Cwd, "commit", "-q", "-m", strings.TrimSpace(text))
	}
	head := testGit(t, ws.Cwd, "rev-parse", "HEAD")
	var run struct {
		SessionID string `json:"sessionId"`
	}
	c.run(&run, "run", "--provider", "gitscript", "--workspace", ws.ID, "hello")
	var restacks []protocol.Restack
	c.run(&restacks, "workspace", "restacks", ws.ID)
	if len(restacks) != 0 {
		t.Fatalf("restacks = %+v", restacks)
	}
	c.refused("workspace not found", "workspace", "restacks", "nosuch")
	session.script(func(_ context.Context, r providers.TurnRequest) error {
		if err := os.WriteFile(filepath.Join(r.Cwd, "a.txt"), []byte("other\n"), 0o644); err != nil {
			return err
		}
		return exec.Command("git", "-C", r.Cwd, "commit", "-q", "-am", "Rewrite").Run()
	})
	for i, flag := range []string{"--reset", "--keep"} {
		var resp protocol.WorkspaceRestackResponse
		c.run(&resp, "workspace", "restack", ws.ID)
		eventually(t, "the restack to end", func() bool {
			c.run(&restacks, "workspace", "restacks", ws.ID)
			return len(restacks) == i+1
		})
		id := resp.Restack.ID
		if r := restacks[i]; r.ID != id || r.Status != protocol.RestackMismatch || len(r.Files) != 1 || r.Files[0].Path != "a.txt" {
			t.Fatalf("restack = %+v", r)
		}
		rewritten := testGit(t, ws.Cwd, "rev-parse", "HEAD")
		c.refused("reset", "workspace", "restack-resolve", id)
		c.refused("reset canceled", "workspace", "restack-resolve", id, "--reset")
		var r protocol.Restack
		c.run(&r, "workspace", "restack-resolve", id, flag, "--yes")
		want := head
		if flag == "--keep" {
			want = rewritten
		}
		if got := testGit(t, ws.Cwd, "rev-parse", "HEAD"); got != want {
			t.Fatalf("%s left HEAD at %s, want %s", flag, got, want)
		}
		c.refused("only a restack", "workspace", "restack-resolve", id, flag, "--yes")
	}
	session.script(nil)
	head = testGit(t, ws.Cwd, "rev-parse", "HEAD")

	if out := strings.TrimSpace(runCLICapture(t, c.addr, "workspace", "cleanup", "kept-branches")); out != "[]" {
		t.Fatalf("kept branches before a cleanup = %s", out)
	}
	c.refused("no cleanup kept", "workspace", "cleanup", "delete-branches", ws.ID, "--yes")
	c.run(&map[string]any{}, "workspace", "cleanup", "run", "--force", ws.ID)
	var kept []struct{ WorkspaceID, Branch, Reason, Commit string }
	c.run(&kept, "workspace", "cleanup", "kept-branches")
	if len(kept) != 1 || kept[0].Branch != "feat/x" || kept[0].WorkspaceID != ws.ID || kept[0].Reason == "" || kept[0].Commit != head {
		t.Fatalf("kept branches = %+v", kept)
	}
	c.refused("delete canceled", "workspace", "cleanup", "delete-branches", ws.ID)

	// A branch that got other work, or whose workspace is back, is no longer one the cleanup left over.
	testGit(t, repo, "branch", "-f", "feat/x", "main")
	if out := strings.TrimSpace(runCLICapture(t, c.addr, "workspace", "cleanup", "kept-branches")); out != "[]" {
		t.Fatalf("kept branches after feat/x moved = %s", out)
	}
	c.refused("no cleanup kept", "workspace", "cleanup", "delete-branches", ws.ID, "--yes")
	testGit(t, repo, "branch", "-f", "feat/x", head)
	runCLICapture(t, c.addr, "workspace", "restore", ws.ID)
	if out := strings.TrimSpace(runCLICapture(t, c.addr, "workspace", "cleanup", "kept-branches")); out != "[]" {
		t.Fatalf("kept branches with the workspace restored = %s", out)
	}
	c.refused("no cleanup kept", "workspace", "cleanup", "delete-branches", ws.ID, "--yes")
	c.run(&map[string]any{}, "workspace", "cleanup", "run", "--force", ws.ID)
	if text := c.table("workspace", "cleanup", "kept-branches"); !strings.Contains(text, head[:7]) {
		t.Fatalf("kept-branches prints %q", text)
	}
	var results []protocol.WorkspaceCleanupBranchResult
	c.run(&results, "workspace", "cleanup", "delete-branches", ws.ID, ws.ID, "--yes")
	if len(results) != 1 || !results[0].Deleted || results[0].Commit != head || testGit(t, repo, "branch", "--list", "feat/x") != "" {
		t.Fatalf("delete-branches = %+v", results)
	}
	if out := strings.TrimSpace(runCLICapture(t, c.addr, "workspace", "cleanup", "kept-branches")); out != "[]" {
		t.Fatalf("kept branches after deleting = %s", out)
	}
}

// A worktree command given a relative repository path must reach the daemon, which runs in another directory, as an absolute one.
func TestWorktreeRelativeCwd(t *testing.T) {
	c := startGitCLI(t)
	repo, _ := newGitRepo(t)
	t.Chdir(repo)
	var res protocol.WorktreeCreateResult
	c.run(&res, "worktree", "create", "--cwd", ".", "--branch", "feat/rel")
	if !filepath.IsAbs(res.Path) || testGit(t, res.Path, "branch", "--show-current") != "feat/rel" {
		t.Fatalf("worktree = %+v", res)
	}
	// The daemon gets the absolute path of a folder that is not here too, so it never finds another one below its own directory.
	c.refused("does not exist", "worktree", "create", "--cwd", "nosuch", "--branch", "feat/stray")
	for _, args := range [][]string{{"worktree", "ls"}, {"checkout", "status"}, {"checkout", "diff"}} {
		if err := runCLIError(c.addr, append(args, "--cwd", "nosuch")...); err != nil && strings.Contains(err.Error(), "absolute path") {
			t.Errorf("kaji %v sent a relative directory: %v", args, err)
		}
	}

	// From a folder inside the repository a relative worktree path is not the one git would find from the repository.
	var second protocol.WorktreeCreateResult
	c.run(&second, "worktree", "create", "--branch", "feat/rel-two")
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	relative := func(path string) string {
		t.Helper()
		rel, err := filepath.Rel(sub, path)
		if err != nil {
			t.Fatal(err)
		}
		return rel
	}
	runCLICapture(t, c.addr, "worktree", "archive", "--cwd", "..", relative(res.Path))
	runCLICapture(t, c.addr, "worktree", "rm", "--cwd", "..", relative(second.Path))
	for _, path := range []string{res.Path, second.Path} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}
}

// The directories of this computer mean nothing to a daemon on another one, so a relative path is refused before anything is sent.
func TestRelativePathForARemoteDaemon(t *testing.T) {
	for _, args := range [][]string{
		{"worktree", "ls", "--cwd", "app"},
		{"worktree", "create", "--branch", "x", "--cwd", "app"},
		{"worktree", "archive", "--cwd", "/srv/app", "../app-wt-x"},
		{"worktree", "rm", "--cwd", "/srv/app", "./app-wt-x"},
		{"checkout", "status", "--cwd", "app"},
		{"forge", "info", "--cwd", "app"},
		{"pr", "checkout", "7", "--cwd", "app"},
		{"clone", "acme/rocket", "--dir", "code/rocket"},
		{"open", "app"},
		{"mirror", "se-1", "app"},
		{"hub", "sync", "app", "/srv/app"},
		{"hub", "sync", "/srv/app", "app"},
		{"bot", "import", "scan", "helper"},
		{"bot", "import", "apply", "helper"},
		{"kiln", "build", "robot.scene.yaml"},
		{"kiln", "save", "robot.glb", "here.glb"},
		{"kiln", "movie", "robot.glb"},
	} {
		cliFails(t, "10.0.0.5:6767", "needs an absolute path", args...)
	}
}

// A pull request named by --pr-number is checked out as `kaji pr checkout` does it: a fork's setup waits for trust, and no branch is moved.
func TestPullRequestNumberCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	repo, remote := newGitRepo(t)
	writeRepoFile(t, repo, ".gitignore", ".env\n")
	writeRepoFile(t, repo, ".worktreeinclude", ".env\n")
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-q", "-m", "Share .env")
	testGit(t, repo, "push", "-q", "origin", "main")
	writeRepoFile(t, repo, ".env", "TOKEN=secret\n")
	fork := filepath.Join(t.TempDir(), "contrib", "rocket.git")
	testGit(t, t.TempDir(), "clone", "-q", "--bare", remote, fork)
	testGit(t, repo, "switch", "-q", "-c", "work")
	testGit(t, repo, "commit", "-q", "--allow-empty", "-m", "From the fork")
	testGit(t, repo, "push", "-q", fork, "work")
	testGit(t, repo, "push", "-q", "origin", "work:refs/pull/9/head")
	head := testGit(t, repo, "rev-parse", "HEAD")
	testGit(t, repo, "switch", "-q", "main")
	testGit(t, repo, "branch", "-D", "work")

	bin := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"repo view") echo '{"name":"rocket","owner":{"login":"acme"}}' ;;
"api graphql") echo '{"data":{"repository":{"pullRequest":{"number":9,"baseRefName":"main","headRefName":"work","isCrossRepository":true,"headRepositoryOwner":{"login":"contrib"},"headRepository":{"sshUrl":"","url":"` + fork + `"}}}}}' ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	c := startGitCLI(t)

	setUp := func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, ".env"))
		return err == nil
	}
	create := func(want string, args ...string) protocol.Workspace {
		t.Helper()
		var list []protocol.Workspace
		c.run(&list, append([]string{"workspace", "create", "--path", repo, "--pr-number", "9"}, args...)...)
		ws := list[0]
		if ws.Branch != want || ws.UntrustedSource == nil || ws.UntrustedSource.HeadRepository != "contrib/rocket" || testGit(t, ws.Cwd, "rev-parse", "HEAD") != head {
			t.Fatalf("workspace of the pull request = %+v, from %+v, want branch %s", ws, ws.UntrustedSource, want)
		}
		if setUp(ws.Cwd) {
			t.Fatal("an untrusted checkout was set up")
		}
		return ws
	}
	ws := create("contrib/work")
	testGit(t, ws.Cwd, "commit", "-q", "--allow-empty", "-m", "Mine")
	mine := testGit(t, ws.Cwd, "rev-parse", "HEAD")
	c.run(&map[string]any{}, "worktree", "archive", ws.Cwd, "--cwd", repo)
	again := create("contrib/work-1")
	create("main-1", "--new-branch", "main")
	if testGit(t, repo, "rev-parse", "contrib/work") != mine || testGit(t, repo, "rev-parse", "main") != testGit(t, repo, "rev-parse", "origin/main") {
		t.Fatal("a checkout moved an existing branch")
	}
	var res protocol.WorktreeCreateResult
	c.run(&res, "worktree", "create", "--cwd", repo, "--mode", "checkout-pr", "--pr-number", "9")
	if res.Branch != "contrib/work-2" || res.UntrustedSource == nil || setUp(res.Path) {
		t.Fatalf("worktree of the pull request = %+v", res)
	}
	c.run(&res, "worktree", "create", "--cwd", repo, "--mode", "checkout-pr", "--pr-number", "9", "--new-branch", "mine")
	if res.Branch != "mine" || res.UntrustedSource == nil {
		t.Fatalf("named worktree of the pull request = %+v", res)
	}

	var trusted protocol.Workspace
	c.run(&trusted, "pr", "trust", again.ID)
	if trusted.UntrustedSource != nil || !setUp(again.Cwd) {
		t.Fatalf("trusted workspace = %+v", trusted)
	}
}

// A flag that the mode has no use for, or a number that names no pull request, is refused in the command's own words before anything is created.
func TestWorktreeFlagsThatDoNotFitCLI(t *testing.T) {
	c := startGitCLI(t)
	repo, _ := newGitRepo(t)
	for _, n := range []string{"0", "-1"} {
		c.refused("--pr-number must be positive", "workspace", "create", "--path", repo, "--pr-number", n)
		c.refused("--pr-number must be positive", "worktree", "create", "--cwd", repo, "--branch", "x", "--pr-number", n)
		c.refused("--pr-number must be positive", "run", "--provider", "demo", "--cwd", repo, "--pr-number", n, "hello")
	}
	c.refused("--mode checkout-pr requires --pr-number", "workspace", "create", "--path", repo, "--mode", "checkout-pr")
	c.refused("require --isolation worktree", "workspace", "create", "--path", repo, "--isolation", "local", "--branch", "x")
	c.refused("--worktree-mode checkout-pr requires --pr-number", "run", "--provider", "demo", "--cwd", repo, "--new-workspace", "worktree", "--worktree-mode", "checkout-pr", "hello")
	c.refused("require --new-workspace worktree", "run", "--provider", "demo", "--cwd", repo, "--branch", "x", "hello")
	for _, args := range [][]string{
		{"--new-branch", "x"},
		{"--branch", "x", "--pr-number", "7"},
		{"--mode", "branch-off", "--new-branch", "x", "--branch", "main"},
		{"--mode", "branch-off", "--new-branch", "x", "--base", "main", "--pr-number", "7"},
		{"--mode", "checkout-branch", "--branch", "main", "--new-branch", "x"},
		{"--mode", "checkout-branch", "--branch", "main", "--base", "main"},
		{"--mode", "checkout-branch", "--branch", "main", "--pr-number", "7"},
		{"--mode", "checkout-pr", "--pr-number", "7", "--branch", "x"},
		{"--mode", "checkout-pr", "--pr-number", "7", "--base", "main"},
	} {
		c.refused(args[len(args)-2], append([]string{"worktree", "create", "--cwd", repo}, args...)...)
	}
	if branches, trees := testGit(t, repo, "branch", "--format", "%(refname:short)"), testGit(t, repo, "worktree", "list"); branches != "main" || strings.Contains(trees, "\n") {
		t.Fatalf("refused commands left the branches %q and the worktrees %q", branches, trees)
	}
}

func TestWorktreeArchiveDetachedCLI(t *testing.T) {
	c := startGitCLI(t)
	repo, _ := newGitRepo(t)
	var res protocol.WorktreeCreateResult
	c.run(&res, "worktree", "create", "--cwd", repo, "--branch", "feat/x")
	testGit(t, res.Path, "checkout", "-q", "--detach")
	testGit(t, res.Path, "commit", "-q", "--allow-empty", "-m", "On no branch")
	for _, name := range []string{"archive", "rm"} {
		c.refused("no branch or tag holds its commit", "worktree", name, res.Path, "--cwd", repo)
	}
	if text := c.table("worktree", "archive", res.Path, "--cwd", repo, "--force"); !strings.HasPrefix(text, "Archived ") || strings.Contains(text, "branch") {
		t.Fatalf("archive prints %q", text)
	}
}

// Notes name files from the repository root, as the diff does, also when the workspace is a folder below it.
func TestReviewNotesBelowRepositoryRoot(t *testing.T) {
	session := &scriptedSession{}
	c := startGitCLI(t, session)
	repo, _ := newGitRepo(t)
	sub := filepath.Join(repo, "sub")
	writeRepoFile(t, sub, "main.go", "package sub\n\nfunc old() {}\n")
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-q", "-m", "Add sub")
	testGit(t, repo, "switch", "-q", "-c", "work")
	writeRepoFile(t, repo, "main.go", "package main\n\nfunc main() { root() }\n")
	writeRepoFile(t, sub, "main.go", "package sub\n\nfunc fresh() {}\n")
	var list []protocol.Workspace
	c.run(&list, "workspace", "create", "--path", sub)
	ws := list[0]
	if ws.Cwd != sub {
		t.Fatalf("workspace at %s, want %s", ws.Cwd, sub)
	}
	note := func(args ...string) []string {
		return append(append([]string{"review", "note"}, args...), "--workspace", ws.ID)
	}
	for _, path := range []string{"main.go", filepath.Join(sub, "main.go")} {
		var n, old protocol.ReviewNote
		c.run(&n, note("add", path+":3", "--body", "New side")...)
		c.run(&old, note("add", path+":3", "--old", "--body", "Old side")...)
		if n.File != "sub/main.go" || n.AnchorText != "func fresh() {}" || n.Outdated || old.File != "sub/main.go" || old.AnchorText != "func old() {}" {
			t.Fatalf("notes on %s = %+v and %+v", path, n, old)
		}
	}

	// The app writes notes on files above the workspace too, some with the name of one inside it.
	cl := client.New(client.Options{URL: "ws://" + c.addr + "/ws"}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	resolved, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.go", filepath.Join(resolved, "main.go")} {
		if _, err := cl.UpsertReviewNotes(t.Context(), ws.ID, []protocol.ReviewNote{{File: name, StartLine: 2, EndLine: 2, Body: "Root", AnchorText: "func main() { root() }"}}); err != nil {
			t.Fatal(err)
		}
	}
	writeRepoFile(t, repo, "main.go", "package main\n\n// Above the root function.\nfunc main() { root() }\n")
	writeRepoFile(t, sub, "main.go", "package sub\n\n// Above the sub function.\nfunc fresh() {}\n")
	var notes []protocol.ReviewNote
	c.run(&notes, note("ls")...)
	root := 0
	for _, n := range notes {
		if n.File == "main.go" {
			root++
		}
		if !n.OnOldSide() && (n.Outdated || n.StartLine != 3) {
			t.Fatalf("note did not follow its line: %+v", n)
		}
	}
	if len(notes) != 6 || root != 2 {
		t.Fatalf("notes = %+v", notes)
	}

	var run struct {
		SessionID string `json:"sessionId"`
	}
	c.run(&run, "run", "--provider", "gitscript", "--workspace", ws.ID, "hello")
	c.run(&map[string]any{}, note("send", "--session", run.SessionID)...)
	for _, want := range []string{"`sub/main.go:4`", "Above the sub function.", "`main.go:4`", "Above the root function."} {
		eventually(t, want+" to reach the session", func() bool { return session.got(want) })
	}
}

// answerOffline runs a command that asks for a confirmation and answers yes once the command has no connection to the daemon left, so that a person may take any time to answer. It returns what the command printed on stdout.
func (c shipCLI) answerOffline(args ...string) string {
	c.t.Helper()
	return c.replyOffline("y", args...)
}

// replyOffline is answerOffline with another answer than yes.
func (c shipCLI) replyOffline(reply string, args ...string) string {
	c.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		c.t.Fatal(err)
	}
	defer ln.Close()
	var open atomic.Int32
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			open.Add(1)
			go func() {
				defer open.Add(-1)
				defer from.Close()
				to, err := net.Dial("tcp", c.addr)
				if err != nil {
					return
				}
				defer to.Close()
				go func() {
					_, _ = io.Copy(to, from)
					to.Close()
				}()
				_, _ = io.Copy(from, to)
			}()
		}
	}()

	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			c.t.Fatal(err)
		}
		c.t.Cleanup(func() { r.Close(); w.Close() })
		return r, w
	}
	stdin, answer := pipe()
	out, stdout := pipe()
	asked, stderr := pipe()
	oldIn, oldOut, oldErr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = stdin, stdout, stderr
	defer func() { os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr }()
	root := newRootCmd()
	root.SetArgs(append([]string{"--host", ln.Addr().String(), "-o", "json"}, args...))
	root.SilenceUsage, root.SilenceErrors = true, true
	done := make(chan error, 1)
	go func() {
		err := root.Execute()
		stdout.Close()
		stderr.Close()
		done <- err
	}()
	if text, err := bufio.NewReader(asked).ReadString(']'); err != nil {
		c.t.Fatalf("kaji %v asked nothing: %q, %v", args, text, <-done)
	}
	eventually(c.t, "the connection to close while the question is open", func() bool { return open.Load() == 0 })
	if _, err := answer.WriteString(reply + "\n"); err != nil {
		c.t.Fatal(err)
	}
	b, _ := io.ReadAll(out)
	if err := <-done; err != nil {
		c.t.Fatalf("kaji %v: %v", args, err)
	}
	return string(b)
}

func TestConfirmationsHoldNoConnection(t *testing.T) {
	session := &scriptedSession{}
	c := startGitCLI(t, session)
	repo, _ := newGitRepo(t)
	var list []protocol.Workspace
	c.run(&list, "workspace", "create", "--path", repo)
	ws := list[0]
	c.run(&map[string]any{}, "review", "note", "add", "main.go:1", "--body", "One", "--workspace", ws.ID)
	c.run(&map[string]any{}, "review", "note", "add", "main.go:3", "--body", "Two", "--workspace", ws.ID)
	c.answerOffline("review", "note", "rm", "--all", "--workspace", ws.ID)
	var notes []protocol.ReviewNote
	if c.run(&notes, "review", "note", "ls", "--all", "--workspace", ws.ID); len(notes) != 0 {
		t.Fatalf("notes left = %+v", notes)
	}

	var run struct {
		SessionID string `json:"sessionId"`
	}
	c.run(&run, "run", "--provider", "gitscript", "--workspace", ws.ID, "hello")
	runCLICapture(t, c.addr, "project", "update", ws.ProjectID, "--ship-mode", "trunk")
	c.refused("ship canceled", "workspace", "ship", ws.ID)
	var shipped protocol.WorkspaceShipResponse
	if out := c.answerOffline("workspace", "ship", ws.ID); json.Unmarshal([]byte(out), &shipped) != nil || shipped.Session == nil || shipped.Session.ID != run.SessionID {
		t.Fatalf("ship printed %q", out)
	}

	c.run(&run, "run", "--provider", "demo", "--cwd", t.TempDir(), "hello")
	c.run(&map[string]any{}, "send", run.SessionID, "go on")
	var prompts []protocol.TimelinePrompt
	c.run(&prompts, "session", "prompts", run.SessionID)
	if len(prompts) != 2 {
		t.Fatalf("prompts = %+v", prompts)
	}
	second := strconv.FormatInt(prompts[1].Seq, 10)
	c.refused("rewind canceled", "session", "rewind", run.SessionID, "--to", second)
	c.answerOffline("session", "rewind", run.SessionID, "--to", second)
	if c.run(&prompts, "session", "prompts", run.SessionID); len(prompts) != 1 {
		t.Fatalf("prompts after the rewind = %+v", prompts)
	}

	plugin := areaRepo(t)
	release := func(version string) {
		writeTestFile(t, plugin, "kaji-plugin.yaml", "id: helper\nname: Helper\nversion: "+version+"\n")
		testGit(t, plugin, "add", "-A")
		testGit(t, plugin, "commit", "-q", "-m", version)
	}
	release("1.0.0")
	c.run(&map[string]any{}, "plugin", "install", "file:///"+strings.TrimPrefix(filepath.ToSlash(plugin), "/"))
	release("1.1.0")
	c.refused("update declined", "plugin", "update", "helper")
	c.answerOffline("plugin", "update", "helper")
	var installed protocol.PluginManifest
	if c.run(&installed, "plugin", "show", "helper"); installed.Version != "1.1.0" {
		t.Fatalf("the plugin after the update = %+v", installed)
	}
}
