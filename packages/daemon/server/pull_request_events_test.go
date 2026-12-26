//go:build !js

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// hookReceiver returns the URL of a webhook and what it gets.
func hookReceiver(t *testing.T) (string, <-chan protocol.HookEvent) {
	t.Helper()
	got := make(chan protocol.HookEvent, 500)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var ev protocol.HookEvent
		if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
			t.Error(err)
		}
		got <- ev
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

// startOnGitHub starts a daemon that is signed in to gh and reads repositories several times a second.
func startOnGitHub(t *testing.T, gh *githubtest.Server, home, cfg string) importHost {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	mock := providers.NewMockProvider()
	mock.StepDelay = time.Millisecond
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{mock}, GitHub: &GitHubOptions{WebURL: gh.URL, APIURL: gh.APIURL()}, ChangeRequestPollInterval: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	h := importHost{d, dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})}
	return h
}

// sessionOn starts a session in a checkout of acme/app that is on branch.
func sessionOn(t *testing.T, cl *client.Client, branch string) string {
	t.Helper()
	dir := t.TempDir()
	gitT(t, dir, "init", "--quiet", "-b", "main")
	gitT(t, dir, "commit", "--quiet", "--allow-empty", "-m", "initial")
	gitT(t, dir, "remote", "add", "origin", "git@github.com:acme/app.git")
	gitT(t, dir, "checkout", "--quiet", "-b", branch)
	res, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: dir, InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Session == nil {
		t.Fatalf("created = %+v, want a session", res)
	}
	return res.Session.ID
}

func appPull(n int, branch, state string) githubtest.Pull {
	return githubtest.Pull{Repository: "acme/app", Number: n, Title: "Change of " + branch, Head: branch, SHA: "sha-" + branch, State: state}
}

// A pull request reaches the webhook, the digest and the event webhook at once, with the session that it belongs to on whichever host that is.
func TestPullRequestEventsReachTheControlCenter(t *testing.T) {
	isolateGit(t)
	gh := githubtest.New(t)
	centerURL, events := hookReceiver(t)
	ownURL, own := hookReceiver(t)
	center := startOnGitHub(t, gh, t.TempDir(), "control_center:\n  enabled: true\n  webhook_url: "+centerURL+"\nevent_webhook:\n  url: "+ownURL+"\n  events: [pr.opened]\n")
	center.signIn(t, t.Context(), gh)
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center.Daemon, center.cl, "alpha", host)

	local := sessionOn(t, center.cl, "feat/local")
	hostClient := dialTestClient(t, t.Context(), client.Options{URL: host.WSURL()}, client.EventHandlers{})
	remote := sessionOn(t, hostClient, "feat/remote")
	if _, err := center.cl.RegisterControlTask(t.Context(), protocol.ControlTaskRegisterRequest{Key: "PROJ-1", SessionID: local}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the repository to be read and the host's session to be known", func() bool {
		st, err := center.cl.ControlStatus(t.Context())
		if err != nil || len(st.Repositories) != 1 || st.Repositories[0].ReadAt == nil {
			return false
		}
		for _, s := range st.Hosts[1].Sessions {
			if s.ID == remote && s.Repository == "acme/app" && s.Branch == "feat/remote" {
				return true
			}
		}
		return false
	})

	isPull := func(typ string) func(protocol.HookEvent) bool {
		return func(ev protocol.HookEvent) bool { return ev.Type == typ }
	}
	gh.SetPull(appPull(713, "feat/local", "open"))
	ev := nextControlEvent(t, events, "the opened pull request", isPull(protocol.HookPROpened))
	if p := ev.PullRequest; p == nil || p.Number != 713 || p.Title != "Change of feat/local" || p.URL != "https://github.com/acme/app/pull/713" {
		t.Fatalf("pull request = %+v", ev.PullRequest)
	}
	if ev.Session == nil || ev.Session.ID != local || ev.ServerID != center.ServerID() || ev.TaskKey != "PROJ-1" {
		t.Errorf("event = %+v, want session %s and its task", ev, local)
	}
	if got := nextControlEvent(t, own, "the event webhook", isPull(protocol.HookPROpened)); got.ID != ev.ID || got.Session == nil || got.Session.ID != local {
		t.Errorf("event webhook got %+v", got)
	}

	gh.SetPull(appPull(712, "feat/remote", "open"))
	ev = nextControlEvent(t, events, "the pull request of the host", isPull(protocol.HookPROpened))
	if ev.Session == nil || ev.Session.ID != remote || ev.ServerID != host.ServerID() || ev.HostName != "alpha" {
		t.Errorf("event = %+v, want session %s of alpha", ev, remote)
	}
	gh.SetPull(appPull(714, "somebody-else", "open"))
	if ev = nextControlEvent(t, events, "a pull request of no session", isPull(protocol.HookPROpened)); ev.Session != nil || ev.ServerID != center.ServerID() {
		t.Errorf("event = %+v", ev)
	}
	if got := nextControlEvent(t, own, "the event webhook", isPull(protocol.HookPROpened)); got.PullRequest.Number != 714 {
		t.Errorf("the event webhook got an event of another daemon: %+v", got)
	}

	gh.SetPull(appPull(713, "feat/local", "merged"))
	merged := nextControlEvent(t, events, "the merge", isPull(protocol.HookPRMerged))
	digest, err := center.cl.ControlDigest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(digest.PullRequests); n != 4 || digest.PullRequests[3].ID != merged.ID || digest.PullRequests[3].TaskKey != "PROJ-1" || digest.PullRequests[1].HostName != "alpha" {
		t.Errorf("digest = %+v", digest.PullRequests)
	}
	// The periodic digest takes them with it.
	center.control.tick(time.Now().Add(-time.Hour))
	center.control.tick(time.Now().Add(time.Second))
	if got := nextControlEvent(t, events, "the digest", isPull(protocol.HookControlDigest)); len(got.Digest.PullRequests) != 4 {
		t.Errorf("sent digest = %+v", got.Digest.PullRequests)
	}
	if digest, err = center.cl.ControlDigest(t.Context(), false); err != nil || len(digest.PullRequests) != 0 {
		t.Errorf("next digest = %+v, %v; want none that were sent before", digest.PullRequests, err)
	}
}

// Without a receiver of the events GitHub is not asked.
func TestPullRequestsAreNotWatchedForNobody(t *testing.T) {
	isolateGit(t)
	gh := githubtest.New(t)
	h := startOnGitHub(t, gh, t.TempDir(), "event_webhook:\n  url: http://127.0.0.1:1/\n  events: [session.idle]\n")
	h.signIn(t, t.Context(), gh)
	sessionOn(t, h.cl, "feat/x")
	h.pulls.sync(t.Context())
	if got := h.pulls.watcher.Repositories(); len(got) != 0 {
		t.Errorf("repositories = %+v", got)
	}
	if _, err := h.cfgMgr.SetConfigValue("event_webhook.events", []string{protocol.HookPRMerged}); err != nil {
		t.Fatal(err)
	}
	h.pulls.sync(t.Context())
	if got := h.pulls.watcher.Repositories(); len(got) != 1 || got[0].Repository != "acme/app" {
		t.Errorf("repositories = %+v, want that of the session", got)
	}
}

func TestGitHubRepository(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:acme/app.git":             "acme/app",
		"https://github.com/acme/next.js":         "acme/next.js",
		"ssh://git@ssh.github.com:443/acme/app":   "acme/app",
		"https://gitlab.com/acme/app.git":         "",
		"https://github.com/acme/group/app":       "",
		"https://github.com/acme":                 "",
		"/srv/git/app.git":                        "",
		"":                                        "",
		"https://github.com/acme/app%3Fstate=all": "",
	} {
		if got := gitHubRepository(remote); got != want {
			t.Errorf("%q = %q, want %q", remote, got, want)
		}
	}
}
