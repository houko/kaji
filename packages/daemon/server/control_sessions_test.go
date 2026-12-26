//go:build !js

package server

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (b *filterBench) progress(id string, p *protocol.SessionProgress) {
	b.host(protocol.HookEvent{Type: protocol.HookSessionProgress, Session: &protocol.HookSession{ID: id}, Progress: p, Time: time.Now().UTC(), ID: "p"})
}

func TestControlCenterFlagsSessionsWithoutProgress(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	b.h.reportsProgress = true
	b.state("a", protocol.HookStateRunning, nil)
	now := time.Now()
	b.check(now.Add(29 * time.Minute))
	b.want("before 30 minutes")
	b.check(now.Add(31 * time.Minute))
	if ev := b.want("after 30 minutes", "session.stuck a")[0]; ev.Stuck == nil || ev.Stuck.Reason != protocol.StuckNoProgress || ev.Stuck.Text != "No progress update for 30m." && ev.Stuck.Text != "No progress update for 31m." {
		t.Errorf("event = %+v", ev.Stuck)
	}
	b.check(now.Add(5 * time.Hour))
	b.want("the same silence again")

	// A report ends it. One that stops in the middle of a phase is stuck as well, one that is done is not.
	b.progress("a", &protocol.SessionProgress{Phase: protocol.PhaseTesting})
	b.check(now.Add(20 * time.Minute))
	b.want("a report")
	b.state("a", protocol.HookStateDone, nil)
	b.check(now.Add(time.Hour))
	b.want("no phase came with the state")
	b.progress("a", &protocol.SessionProgress{Phase: protocol.PhaseTesting})
	b.check(now.Add(time.Hour))
	if ev := b.want("stopped while testing", "session.stuck a")[0]; ev.Stuck.Reason != protocol.StuckStopped {
		t.Errorf("event = %+v", ev.Stuck)
	}
	b.progress("a", &protocol.SessionProgress{Phase: protocol.PhaseDone})
	b.check(now.Add(9 * time.Hour))
	b.want("done")

	// A session that waits for its children gets on when they do.
	b.state("lead", protocol.HookStateWaiting, nil)
	b.c.mu.Lock()
	lead := b.h.sessions["lead"]
	lead.ProgressAt = new(now.Add(-time.Hour))
	b.h.sessions["lead"] = lead
	b.h.sessions["child"] = protocol.ControlSession{HookSession: protocol.HookSession{ID: "child", ParentSessionID: "lead"}, State: protocol.HookStateRunning, ProgressAt: &now}
	b.c.mu.Unlock()
	b.check(now.Add(time.Minute))
	b.want("a lead whose child works")

	b.set("no_progress_after", "off")
	b.check(now.Add(9 * time.Hour))
	b.want("switched off")
	b.set("no_progress_after", "1h")
	b.h.reportsProgress = false
	b.check(now.Add(9 * time.Hour))
	b.want("a host too old to report")
}

func TestControlCenterAsksForAReportedNeedOnce(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	b.h.reportsProgress = true
	since := time.Now().UTC().Truncate(time.Second)
	needs := &protocol.SessionProgress{Phase: protocol.PhaseImplementing, Needs: []protocol.SessionNeed{{Kind: protocol.NeedCredentials, Text: "a key", Since: since}}}
	b.state("a", protocol.HookStateRunning, nil)
	b.progress("a", needs)
	ev := b.want("a need of a session that works on", "session.question a")[0]
	if ev.State != protocol.HookStateRunning || ev.Progress == nil || ev.Progress.Needs[0].Text != "a key" || ev.NeedsInputSince == nil {
		t.Errorf("event = %+v", ev)
	}
	b.host(protocol.HookEvent{Type: protocol.HookSessionState, Session: &protocol.HookSession{ID: "a"}, State: protocol.HookStateNeedsInput, NeedsInputSince: &since, Progress: needs})
	b.want("the same need once the session stopped")
	b.check(since.Add(10 * time.Minute))
	b.want("after 10 minutes", "session.stuck a")
	if w := b.c.status(t.Context()).NeedsInput; len(w) != 1 || len(w[0].Needs) != 1 {
		t.Errorf("waiting = %+v", w)
	}
}

// What a session reports and what its host sees of it come out of one query and in the digest, for sessions of the center and of a host alike.
func TestControlSessions(t *testing.T) {
	isolateGit(t)
	gh := githubtest.New(t)
	url, events := hookReceiver(t)
	center := startOnGitHub(t, gh, t.TempDir(), "control_center:\n  enabled: true\n  webhook_url: "+url+"\n  events: [session.question, session.idle]\n")
	center.signIn(t, t.Context(), gh)
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center.Daemon, center.cl, "alpha", host)
	hostClient := dialTestClient(t, t.Context(), client.Options{URL: host.WSURL()}, client.EventHandlers{})
	local, remote := sessionOn(t, center.cl, "feat/local"), sessionOn(t, hostClient, "feat/remote")
	for range 2 {
		nextControlEvent(t, events, "the first turns", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionIdle })
	}
	gh.SetPull(appPull(712, "feat/remote", "open"))

	half := 50
	if _, err := hostClient.ReportSessionProgress(t.Context(), protocol.SessionProgressReport{
		SessionID: remote, Phase: protocol.PhaseBlocked, Activity: "The staging tests need a key", Percent: &half,
		Needs:       []protocol.SessionNeed{{Kind: protocol.NeedCredentials, Text: "a key for staging"}},
		PullRequest: "https://github.com/acme/app/pull/712", Tests: &protocol.SessionTestResults{Passed: 9, Failed: 1},
	}); err != nil {
		t.Fatal(err)
	}
	ev := nextControlEvent(t, events, "the need", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionQuestion })
	if ev.Session.ID != remote || ev.HostName != "alpha" || ev.State != protocol.HookStateNeedsInput || ev.Progress == nil || ev.Progress.Needs[0].Kind != protocol.NeedCredentials {
		t.Fatalf("event = %+v", ev)
	}

	var r protocol.ControlSessionReport
	waitFor(t, 30*time.Second, "the pull request in the report", func() bool {
		res, err := center.cl.ControlSessions(t.Context(), protocol.ControlSessionsRequest{NeedsInput: true})
		if err != nil || len(res.Sessions) != 1 {
			return false
		}
		r = res.Sessions[0]
		return len(r.PullRequests) == 1 && r.PullRequests[0].Title != ""
	})
	if r.SessionID != remote || r.HostName != "alpha" || r.ServerID != host.ServerID() || r.Provider != "demo" || r.Repository != "acme/app" || r.Branch != "feat/remote" || r.Directory == "" {
		t.Errorf("report = %+v", r)
	}
	if r.State != protocol.HookStateNeedsInput || r.Phase != protocol.PhaseBlocked || !r.PhaseReported || *r.Percent != 50 || r.Activity != "The staging tests need a key" || r.Tests.Failed != 1 || r.LastActivityAt == nil || r.ProgressAgeSeconds == nil {
		t.Errorf("progress = %+v", r)
	}
	if n := r.Needs; len(n) != 1 || n[0].Text != "a key for staging" || n[0].AgeSeconds > 60 {
		t.Errorf("needs = %+v", n)
	}
	if p := r.PullRequests[0]; p.Number != 712 || p.State != "open" || p.Title != "Change of feat/remote" {
		t.Errorf("pull request = %+v", p)
	}
	if r.Git == nil || r.Incomplete != "" {
		t.Errorf("git = %+v, %q", r.Git, r.Incomplete)
	}

	digest, err := center.cl.ControlDigest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	// The session that waits comes first.
	if len(digest.Sessions) != 2 || digest.Sessions[0].SessionID != remote || digest.Sessions[0].Needs == nil || digest.Sessions[1].SessionID != local || digest.Sessions[1].State != protocol.HookStateDone {
		t.Errorf("digest = %+v", digest.Sessions)
	}

	// Any daemon answers for its own sessions.
	own, err := hostClient.ControlSessions(t.Context(), protocol.ControlSessionsRequest{SessionIDs: []string{remote}})
	if err != nil || len(own.Sessions) != 1 || own.Sessions[0].Phase != protocol.PhaseBlocked || own.NoProgressAfterSeconds != 30*60 {
		t.Errorf("the host says %+v, %v", own, err)
	}

	// A message is the answer. What the turn then does by itself is not reported as a need.
	if _, err := host.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: remote, Text: "here is the key"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the answered session to be done", func() bool {
		res, err := center.cl.ControlSessions(t.Context(), protocol.ControlSessionsRequest{Host: "alpha", States: []string{protocol.HookStateDone}})
		return err == nil && len(res.Sessions) == 1 && res.Sessions[0].Needs == nil && res.Sessions[0].Steps == 2
	})

	// A host that is away is shown as last known.
	host.Close()
	waitFor(t, 30*time.Second, "the host to be offline", func() bool {
		res, err := center.cl.ControlSessions(t.Context(), protocol.ControlSessionsRequest{Host: "alpha"})
		return err == nil && len(res.Sessions) == 1 && res.Sessions[0].HostOffline && res.Sessions[0].Incomplete != ""
	})
}

func TestAskedNeeds(t *testing.T) {
	now := time.Now()
	got := startMockDaemon(t, t.TempDir(), "127.0.0.1:0").askedNeeds(protocol.SessionSnapshot{
		PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p", ToolName: "Bash", Command: "make  ship TOKEN=hunter2", CreatedAt: now}},
		PendingQuestions: []protocol.SessionQuestionRequest{
			{ID: "q", Questions: []protocol.SessionQuestionItem{{Question: "Which one?", Options: []protocol.SessionQuestionOption{{Label: "A"}}}}, CreatedAt: now},
			{ID: "r", Kind: "plan", CreatedAt: now},
		},
	})
	var texts []string
	for _, n := range got {
		texts = append(texts, n.RequestID+" "+n.Kind+" "+n.Text)
	}
	if want := []string{"p approval Bash: make ship TOKEN=[redacted]", "q decision Which one?", "r approval a plan"}; !slices.Equal(texts, want) {
		t.Errorf("needs = %q, want %q", texts, want)
	}
}
