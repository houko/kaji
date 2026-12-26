//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type importHost struct {
	*Daemon
	cl *client.Client
}

// newImportHost starts a daemon with a CPU that is cpu percent busy and whose GitHub is gh, on a computer without a GitHub sign-in of its own.
func newImportHost(t *testing.T, ctx context.Context, gh *githubtest.Server, cpu float64) importHost {
	t.Helper()
	load := func() protocol.MachineStatus {
		total, free := uint64(32<<30), uint64(28<<30)
		return protocol.MachineStatus{Cores: 8, CPUBusyPercent: &cpu, MemoryTotal: &total, MemoryAvailable: &free}
	}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: load, GitHub: &GitHubOptions{WebURL: gh.URL, APIURL: gh.APIURL()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return importHost{d, dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})}
}

func (h importHost) signIn(t *testing.T, ctx context.Context, gh *githubtest.Server) {
	t.Helper()
	gh.Approve()
	if _, err := h.cl.GitHubConnectStart(ctx, githubtest.ClientID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "GitHub sign-in", func() bool {
		st, err := h.cl.GitHubStatus(ctx)
		return err == nil && st.Connected
	})
}

// isolateGit gives git a home of its own whose credential helper writes down whatever git asks it to keep.
func isolateGit(t *testing.T) (kept string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GH_CONFIG_DIR", filepath.Join(home, "gh"))
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	kept = filepath.Join(home, "kept")
	gitT(t, home, "config", "--global", "credential.helper", `!f() { if test "$1" = store; then cat >> "`+filepath.ToSlash(kept)+`"; fi; }; f`)
	gitT(t, home, "config", "--global", "user.name", "Kaji Test")
	gitT(t, home, "config", "--global", "user.email", "test@kaji.dev")
	return kept
}

// noTokenIn fails when a file below dir holds the token.
func noTokenIn(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(b), githubtest.Token) {
			t.Errorf("the token is in %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestImportPrivateRepository(t *testing.T) {
	kept := isolateGit(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	gh := githubtest.New(t)
	origin := gh.AddGitRepo(t, "acme/shop", "The web store")
	h := newImportHost(t, ctx, gh, 5)
	address := gh.URL + "/acme/shop.git"

	if _, err := h.cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: address}); err == nil || !strings.Contains(err.Error(), "kaji project github login") {
		t.Fatalf("import without a sign-in: %v", err)
	}
	h.signIn(t, ctx, gh)
	repos, err := h.cl.GitHubRepos(ctx, protocol.GitHubRepoListRequest{Query: "shop"})
	if err != nil || len(repos.Repos) != 1 || repos.Repos[0].CloneURL != address {
		t.Fatalf("repositories: %+v, %v", repos, err)
	}

	// Two imports at once make one project.
	var wg sync.WaitGroup
	var got [2]protocol.ProjectImportResponse
	for i := range got {
		wg.Go(func() {
			var err error
			if got[i], err = h.cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: address}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	proj := got[0].Project
	if proj.ID != got[1].Project.ID || got[0].Existing == got[1].Existing {
		t.Fatalf("two imports: %+v", got)
	}
	want := filepath.Join(h.cfgMgr.HomeDir(), "projects", "127.0.0.1", "acme", "shop")
	if proj.Path != want || proj.Name != "shop" || proj.RemoteURL != address || proj.DefaultBranch != "main" {
		t.Fatalf("project: %+v", proj)
	}

	// The daemon's git commands in the project have the access too.
	gitT(t, proj.Path, "checkout", "--quiet", "-b", "work")
	gitT(t, proj.Path, "commit", "--quiet", "--allow-empty", "-m", "work")
	if err := h.git.Push(ctx, proj.Path); err != nil {
		t.Fatalf("push: %v", err)
	}
	if err := h.git.FetchBranch(ctx, proj.Path, "main"); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	other := filepath.Join(t.TempDir(), "other")
	gitT(t, filepath.Dir(other), "clone", "--quiet", "-b", "work", origin, other)
	gitT(t, other, "commit", "--quiet", "--allow-empty", "-m", "more")
	gitT(t, other, "push", "--quiet")
	if err := h.git.Pull(ctx, proj.Path); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if subject := strings.TrimSpace(gitT(t, proj.Path, "log", "-1", "--format=%s")); subject != "more" {
		t.Fatalf("pull left the branch at %q", subject)
	}

	// A hook is neither given the token nor skipped.
	if runtime.GOOS != "windows" {
		hook := filepath.Join(proj.Path, ".git", "hooks", "pre-push")
		if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(hook, []byte("#!/bin/sh\nenv > hook-env\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitT(t, proj.Path, "commit", "--quiet", "--allow-empty", "-m", "hooked")
		if err := h.git.Push(ctx, proj.Path); err == nil || !strings.Contains(err.Error(), "pre-push hook") {
			t.Fatalf("push with a hook: %v", err)
		}
	}

	noTokenIn(t, proj.Path)
	noTokenIn(t, h.cfgMgr.HomeDir())
	if b, err := os.ReadFile(kept); err == nil {
		t.Fatalf("git handed the login to the user's credential helper: %s", b)
	}
	if logins := gh.GitLogins(); len(logins) == 0 || slices.ContainsFunc(logins, func(u string) bool { return u != "x-access-token" }) {
		t.Fatalf("git signed in as %q", logins)
	}
	if env, err := h.secrets.Env(""); err != nil || strings.Contains(strings.Join(mapValues(env), " "), githubtest.Token) {
		t.Fatal("the token is in the environment of sessions")
	}

	// A deleted project leaves its files, which a new import takes up again.
	if err := h.cl.RemoveProject(ctx, proj.ID); err != nil {
		t.Fatal(err)
	}
	again, err := h.cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: address})
	if err != nil || !again.Existing || again.Project.Path != proj.Path {
		t.Fatalf("import after the project was deleted: %+v, %v", again, err)
	}
}

func TestImportFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	h := newImportHost(t, ctx, githubtest.New(t), 5)
	cfg, err := h.cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Projects.Root = "code"
	if _, err := h.cl.SetDaemonConfig(ctx, cfg); err == nil {
		t.Fatal("a relative folder was accepted")
	}
	cfg.Projects.Root = "~/code"
	if _, err := h.cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	// Two repositories of one name on this computer, the second beside the first.
	for i, want := range []string{"shop", "shop-2"} {
		origin := filepath.Join(home, "remotes", string(rune('a'+i)), "shop.git")
		if err := os.MkdirAll(filepath.Dir(origin), 0o755); err != nil {
			t.Fatal(err)
		}
		gitT(t, home, "init", "--quiet", "--bare", "-b", "main", origin)
		got, err := h.cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: origin})
		if err != nil {
			t.Fatal(err)
		}
		if got.Project.Path != filepath.Join(home, "code", "local", want) {
			t.Errorf("import %d went to %s", i, got.Project.Path)
		}
	}
	if _, err := h.cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: "shop"}); err == nil || !strings.Contains(err.Error(), "owner/repo") {
		t.Errorf("a name without an owner: %v", err)
	}
}

func TestFolderName(t *testing.T) {
	for in, want := range map[string]string{"shop": "shop", ".github": ".github", "..": "_", ".": "_", "a:b": "a-b", `a\b`: "a-b", "name.": "name"} {
		if got := folderName(in); got != want {
			t.Errorf("folderName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWithoutLogin(t *testing.T) {
	for in, want := range map[string]string{
		"https://mona:secret@github.com/acme/shop.git": "https://github.com/acme/shop.git",
		"ssh://git:secret@example.com/acme/shop":       "ssh://git@example.com/acme/shop",
		"git@github.com:acme/shop.git":                 "git@github.com:acme/shop.git",
		"/srv/git/shop.git":                            "/srv/git/shop.git",
	} {
		if got := withoutLogin(in); got != want {
			t.Errorf("withoutLogin(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSyncedProjectTakesPlacedWork(t *testing.T) {
	isolateGit(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	gh := githubtest.New(t)
	gh.AddGitRepo(t, "acme/shop", "")
	here, there := newImportHost(t, ctx, gh, 70), newImportHost(t, ctx, gh, 5)
	here.signIn(t, ctx, gh)
	imported, err := here.cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: gh.URL + "/acme/shop"})
	if err != nil {
		t.Fatal(err)
	}
	host, err := here.cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: there.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "host link online", func() bool {
		_, _, err := here.conn.links.Client(host.ID)
		return err == nil
	})
	place := protocol.CreateWorkspaceRequest{
		ProjectID: imported.Project.ID, Cwd: imported.Project.Path, CreateWorktree: true,
		InitialSession: &protocol.SessionConfig{Provider: "demo", Mode: "default"}, InitialPrompt: "hello", Placement: &protocol.PlacementRequest{},
	}
	here.conn.placer.Refresh(ctx)
	if resp, err := here.cl.CreateWorkspace(ctx, place); err != nil || resp.Host != nil {
		t.Fatalf("while the other host has no access to the project: %+v, %v", resp.Host, err)
	}

	// The other host does not get this one's sign-in: it needs its own.
	sync := protocol.ProjectSyncRequest{ProjectID: imported.Project.ID, HostID: "Build Server"}
	if _, err := here.cl.SyncProject(ctx, sync); err == nil || !strings.Contains(err.Error(), "Build Server could not import shop") || strings.Contains(err.Error(), githubtest.Token) {
		t.Fatalf("sync to a host without access: %v", err)
	}
	there.signIn(t, ctx, gh)
	got, err := here.cl.SyncProject(ctx, sync)
	if err != nil {
		t.Fatal(err)
	}
	if got.Existing || got.Host.ID != host.ID || !strings.HasPrefix(got.Project.Path, there.cfgMgr.HomeDir()) {
		t.Fatalf("sync: %+v", got)
	}
	if again, err := here.cl.SyncProject(ctx, sync); err != nil || !again.Existing {
		t.Fatalf("second sync: %+v, %v", again, err)
	}
	here.conn.placer.Refresh(ctx)
	resp, err := here.cl.CreateWorkspace(ctx, place)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Host == nil || resp.Host.ID != host.ID {
		t.Fatalf("placed on %+v", resp.Host)
	}
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// A host that signed in to GitHub through Kaji only has no ssh key there.
func TestImportOverSSHFallsBackToTheSignIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	isolateGit(t)
	ssh := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(ssh, []byte("#!/bin/sh\necho 'Host key verification failed.' >&2\nexit 255\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", ssh)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	gh := githubtest.New(t)
	gh.AddGitRepo(t, "acme/shop", "")
	h := newImportHost(t, ctx, gh, 5)
	address := "git@127.0.0.1:acme/shop.git"
	if _, err := h.cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: address}); err == nil {
		t.Fatal("ssh without a key worked")
	}
	h.signIn(t, ctx, gh)
	got, err := h.cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: address})
	if err != nil {
		t.Fatal(err)
	}
	if got.Project.RemoteURL != gh.URL+"/acme/shop.git" {
		t.Fatalf("origin: %s", got.Project.RemoteURL)
	}
}
