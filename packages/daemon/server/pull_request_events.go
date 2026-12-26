//go:build !js

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cli/go-gh/v2/pkg/auth"
	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/daemon/repowatch"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// pullRequestSync is how often the watched repositories are brought in line with the sessions and the config.
	pullRequestSync = 15 * time.Second
	// gitHubSignInFresh is how long a sign-in is used before it is looked up again, which can start gh.
	gitHubSignInFresh = 5 * time.Minute
	gitHubTimeout     = 20 * time.Second
)

// pullRequestEvents watches the GitHub repositories of the sessions, on this daemon and on the hosts it is the control center of, and gives what happens to their pull requests to the event webhook and the control center. The hosts of a center do not watch for it, so each repository is read once.
type pullRequestEvents struct {
	d       *Daemon
	watcher *repowatch.Watcher
	hook    *gitHubHook
	stop    context.CancelFunc
	done    chan struct{}

	mu       sync.Mutex
	client   *github.Client
	token    string
	signInAt time.Time
	// expires is when GitHub says that the token ends, zero for one that does not or whose end is not known. problem says why there is no sign-in although there was one, and refusedToken is the one that GitHub did not accept.
	expires      time.Time
	problem      string
	refusedToken string

	// remotes are the origins of projects that got one after they were added, by path. They have a lock of their own, as looking up the sign-in can take seconds.
	remotesMu sync.Mutex
	remotes   map[string]string
}

func (d *Daemon) startPullRequestEvents() {
	p := d.pulls
	p.watcher = repowatch.New(repowatch.Deps{
		File:     filepath.Join(d.cfgMgr.HomeDir(), "pull-request-events.json"),
		Client:   p.gitHub,
		Refused:  p.refused,
		Owners:   p.owners,
		Emit:     p.emit,
		Logf:     func(format string, args ...any) { d.logger().Warn(fmt.Sprintf(format, args...)) },
		Interval: d.opts.ChangeRequestPollInterval,
		Settle:   d.opts.ChangeRequestPollInterval,
	})
	p.hook = &gitHubHook{d: d, deliver: p.watcher.Deliver}
	ctx, cancel := context.WithCancel(context.Background())
	p.stop, p.done = cancel, make(chan struct{})
	p.watcher.Start()
	every := pullRequestSync
	if i := d.opts.ChangeRequestPollInterval; i > 0 {
		every = min(every, i)
	}
	go func() {
		defer close(p.done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			p.sync(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (p *pullRequestEvents) close() {
	p.stop()
	<-p.done
	p.hook.close()
	p.watcher.Close()
}

// sync watches the repositories of the current sessions. While nobody wants the events it watches for merges in those that have worktrees, which are cleaned up then, or nothing when that is off too.
func (p *pullRequestEvents) sync(ctx context.Context) {
	cfg := p.d.cfgMgr.Config()
	if !cfg.ControlCenter.Enabled && !slices.ContainsFunc(protocol.PullRequestEventTypes, cfg.EventWebhook.Wants) {
		p.syncMerges(ctx, cfg.PullRequestEvents)
		p.hook.sync("")
		p.watcher.Listening(false)
		return
	}
	p.findRemotes(ctx)
	var used []string
	for _, o := range p.owners() {
		// A host may be of any version, and the name becomes part of a request.
		if protocol.ValidGitHubRepository(o.Session.Repository) {
			used = append(used, o.Session.Repository)
		}
	}
	if ctx.Err() != nil {
		return
	}
	p.watcher.Sync(used, cfg.PullRequestEvents)
	addr := cfg.PullRequestEvents.Webhook.Listen
	if !cfg.PullRequestEvents.Watches() || p.d.opts.StudioPractice {
		addr = ""
	}
	opened, open := p.hook.sync(addr)
	if opened {
		// The port may have been another one until now.
		p.watcher.Listening(false)
	}
	p.watcher.Listening(open)
}

// syncMerges is sync for a daemon that only cleans up after merges. The poller of the workspaces sees a merge as well, but it asks with GraphQL, whose quota every tool of the user shares and which is often used up.
func (p *pullRequestEvents) syncMerges(ctx context.Context, cfg protocol.PullRequestEventsConfig) {
	var used []string
	if p.d.mergedCleanupRuleOn() {
		p.findRemotes(ctx)
		targets, err := p.d.cleanupTargets("")
		if err != nil {
			return
		}
		seen := map[string]bool{}
		for _, ws := range targets {
			if seen[ws.ProjectID] || !p.d.workspaceMergedRuleOn(ws) {
				continue
			}
			seen[ws.ProjectID] = true
			if proj, ok, err := p.d.store.GetProject(ws.ProjectID); err == nil && ok {
				if repo := gitHubRepository(cmp.Or(proj.RemoteURL, p.remote(proj.Path))); repo != "" {
					used = append(used, repo)
				}
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	if len(used) == 0 {
		off := false
		cfg = protocol.PullRequestEventsConfig{Enabled: &off}
	}
	cfg.MergesOnly = true
	p.watcher.Sync(used, cfg)
}

// findRemotes looks up the origin of projects that had none when they were added.
func (p *pullRequestEvents) findRemotes(ctx context.Context) {
	projects, err := p.d.store.ListProjects()
	if err != nil {
		return
	}
	for _, proj := range projects {
		if !proj.IsGitRepo || proj.RemoteURL != "" || p.remote(proj.Path) != "" {
			continue
		}
		if remote := p.d.git.RemoteURL(ctx, proj.Path); remote != "" {
			p.remotesMu.Lock()
			p.remotes[proj.Path] = remote
			p.remotesMu.Unlock()
		}
	}
}

func (p *pullRequestEvents) remote(path string) string {
	p.remotesMu.Lock()
	defer p.remotesMu.Unlock()
	return p.remotes[path]
}

// gitHub signs in as gh does on this computer, or else with the daemon's own sign-in.
func (p *pullRequestEvents) gitHub(ctx context.Context) (*github.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client != nil && time.Since(p.signInAt) < gitHubSignInFresh {
		return p.client, nil
	}
	token, renewed := "", false
	replaced := p.d.opts.GitHub
	if replaced == nil {
		token, _ = auth.TokenForHost("github.com")
	}
	if token == "" {
		// The daemon renews this one by itself, so its end is no news.
		token, renewed = p.d.git.GitHubToken(ctx), true
	}
	if token == "" {
		if p.token != "" || p.refusedToken != "" {
			p.problem = "This computer is not signed in to GitHub any more."
		}
		p.client, p.token = nil, ""
		return nil, errors.New("this computer is not signed in to GitHub: use gh auth login or kaji project github login")
	}
	p.signInAt = time.Now()
	if token != p.refusedToken {
		p.problem, p.refusedToken = "", ""
	}
	// The client knows GitHub's limits, so it is kept while the sign-in is the same.
	if p.client != nil && p.token == token {
		return p.client, nil
	}
	opts := []github.ClientOptionsFunc{github.WithTimeout(gitHubTimeout), github.WithAuthToken(token)}
	if !renewed {
		opts = append(opts, github.WithTransport(expiryReader{p}))
	}
	if replaced != nil && replaced.APIURL != "" {
		opts = append(opts, github.WithURLs(&replaced.APIURL, nil))
	}
	client, err := github.NewClient(opts...)
	if err != nil {
		return nil, err
	}
	p.client, p.token, p.expires = client, token, time.Time{}
	return client, nil
}

// expiryReader notes when the token ends, which GitHub says in every answer to a token that does.
type expiryReader struct{ p *pullRequestEvents }

func (r expiryReader) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return res, err
	}
	raw := res.Header.Get("GitHub-Authentication-Token-Expiration")
	for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700"} {
		if at, err := time.Parse(layout, raw); err == nil {
			r.p.mu.Lock()
			r.p.expires = at.UTC()
			r.p.mu.Unlock()
			break
		}
	}
	return res, nil
}

// signIn says when the sign-in to GitHub ends, zero when that is not known, and what is wrong with it.
func (p *pullRequestEvents) signIn() (expires time.Time, problem string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.expires, p.problem
}

// refused looks the sign-in up again at the next read.
func (p *pullRequestEvents) refused() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.token != "" {
		p.problem, p.refusedToken = "GitHub does not accept the sign-in any more.", p.token
	}
	p.client, p.token, p.expires = nil, "", time.Time{}
}

// owners lists the sessions that are not archived: those of this daemon, and those of the hosts it is the control center of as they last reported them.
func (p *pullRequestEvents) owners() []repowatch.Owner {
	serverID := p.d.cfgMgr.ServerID()
	var out []repowatch.Owner
	for _, snap := range p.d.sessions.List("", false) {
		out = append(out, repowatch.Owner{ServerID: serverID, Session: p.d.hookSession(snap)})
	}
	c := p.d.control
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, h := range c.hosts {
		for _, s := range h.sessions {
			out = append(out, repowatch.Owner{ServerID: h.serverID, Session: s.HookSession})
		}
	}
	return out
}

// sessionMerged reports that the change request ref, which the session opened, was merged. Other centers get it over their link; here the watcher sends it, unless it saw the merge first.
func (p *pullRequestEvents) sessionMerged(snap protocol.SessionSnapshot, ref protocol.ChangeRequestRef) {
	s := p.d.hookSession(snap)
	p.d.eventHooks.record(protocol.HookEvent{Type: protocol.HookPRMerged, Session: &s, PullRequest: &protocol.HookPullRequest{ChangeRequestRef: ref, State: protocol.PRChangeMerged}}, false)
	p.d.pullRequestMerged(protocol.HookPullRequest{ChangeRequestRef: ref}, s.WorkspaceID)
	p.watcher.Merged(ref, repowatch.Owner{ServerID: p.d.cfgMgr.ServerID(), Session: s})
}

// emit sends ev to the control center and to the event webhook. It is not in the event log for other centers, which watch the repositories themselves and get the merges of its sessions from sessionMerged.
func (p *pullRequestEvents) emit(ev repowatch.Event) {
	out := protocol.HookEvent{ID: ev.ID, Type: ev.Type, Time: ev.Time, PullRequest: &ev.PullRequest}
	c := p.d.control
	c.mu.Lock()
	h, s := c.pullOwnerLocked(ev)
	out.Session = s
	if !c.closed {
		c.sendLocked(h, out)
	}
	local := h == c.local
	c.mu.Unlock()
	if ev.Type == protocol.HookPRMerged {
		workspace := ""
		if local && s != nil {
			workspace = s.WorkspaceID
		}
		p.d.pullRequestMerged(ev.PullRequest, workspace)
	}
	if local {
		// The event webhook reports on this daemon only.
		p.d.eventHooks.sender.Emit(out)
		if out.Type == protocol.HookPRReviewRequested {
			// The task ledger learns the rest from the link that the session keeps, on hosts that watch nothing too.
			p.d.tasks.event(out)
		}
	}
}

// pullOwnerLocked is the daemon and the session of a pull request; the control center itself and nil when no session is known, or its host is gone.
func (c *controlCenter) pullOwnerLocked(ev repowatch.Event) (*controlHost, *protocol.HookSession) {
	if ev.Owner != nil {
		if h := c.hostOfLocked(ev.Owner.ServerID); h != nil {
			return h, &ev.Owner.Session
		}
	}
	return c.local, nil
}

// hookSession describes a session with the repository, the branch and the change requests it works on.
func (d *Daemon) hookSession(a protocol.SessionSnapshot) protocol.HookSession {
	out := hookSessionBase(a)
	if refs, err := d.store.ListSessionPRRefs(a.ID); err == nil {
		for _, r := range refs {
			if r.Origin == protocol.SessionPRRefCreated {
				out.PullRequests = append(out.PullRequests, r.URL)
			}
		}
	}
	if a.WorkspaceID == "" {
		return out
	}
	ws, ok, err := d.store.GetWorkspace(a.WorkspaceID)
	if err != nil || !ok {
		return out
	}
	out.Branch = ws.Branch
	if st := ws.CheckoutStatus; st != nil && st.Branch != "" {
		out.Branch = st.Branch
	}
	if strings.HasPrefix(out.Branch, "(") {
		// "(detached)" is no branch.
		out.Branch = ""
	}
	if proj, ok, err := d.store.GetProject(ws.ProjectID); err == nil && ok {
		remote := proj.RemoteURL
		if remote == "" {
			remote = d.pulls.remote(proj.Path)
		}
		out.Repository = gitHubRepository(remote)
	}
	return out
}

// gitHubRepository is the owner/name of a remote on github.com, or empty.
func gitHubRepository(remote string) string {
	r, ok := gitremote.Parse(remote)
	if !ok || !slices.Contains([]string{"github.com", "www.github.com", "ssh.github.com"}, strings.ToLower(r.Host)) {
		return ""
	}
	name := r.Owner() + "/" + r.Repo()
	if !protocol.ValidGitHubRepository(name) {
		return ""
	}
	return name
}
