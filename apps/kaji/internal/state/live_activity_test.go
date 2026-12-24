//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var liveNow = time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)

func liveAsk(id, command string) protocol.AgentPermissionRequest {
	return protocol.AgentPermissionRequest{ID: id, ToolName: "Bash", Command: command, CreatedAt: liveNow.Add(-time.Minute)}
}

// A conversation shows once, with the most urgent state among its agents; what the user put away does not show.
func TestLiveAgentsOf(t *testing.T) {
	running := func(id, parent, ws string) protocol.AgentSnapshot {
		return protocol.AgentSnapshot{ID: id, Title: "Title " + id, ParentAgentID: parent, WorkspaceID: ws, Status: protocol.AgentStatusRunning, UpdatedAt: liveNow}
	}
	child := running("child", "lead", "w1")
	child.PendingPermissions = []protocol.AgentPermissionRequest{liveAsk("p1", "ls")}
	helper := running("helper", "quiet", "w1")
	quiet := protocol.AgentSnapshot{ID: "quiet", Title: "Quiet lead", WorkspaceID: "w1"}
	later := liveNow.Add(time.Hour)
	list := liveAgentsOf("srv", []protocol.Workspace{{ID: "w1"}, {ID: "w2", SnoozedUntil: &later}, {ID: "w3", Muted: true}},
		[]protocol.AgentSnapshot{running("lead", "", "w1"), child, quiet, helper, running("away", "", "w2"), running("muted", "", "w3"), {ID: "idle", WorkspaceID: "w1"}}, liveNow, NewTurnClock())
	sortLive(list)
	var got []string
	for _, a := range list {
		got = append(got, fmt.Sprintf("%s %q %d %s %v", a.ID, a.Title, a.Kind, a.Asker.ID, a.Muted))
	}
	want := []string{`lead "Title child" 0 child false`, `quiet "Quiet lead" 5 helper false`, `muted "Title muted" 5 muted true`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("live agents:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A press answers only the request it was drawn for: not another one, not one whose command changed, and with Allow once not one that came with company.
func TestLivePressMatches(t *testing.T) {
	ask := liveAsk("p1", "git status")
	press := livePress{Allow: true, Server: "srv", Agent: "a1", Permission: "p1", Asked: ask.CreatedAt.UnixNano(), Operation: liveDigest("git status")}
	if back, ok := parseLivePress(encodeLivePress(press)); !ok || back != press {
		t.Fatalf("the press came back as %+v", back)
	}
	deny := press
	deny.Allow = false
	snap := func(asks ...protocol.AgentPermissionRequest) protocol.AgentSnapshot {
		return protocol.AgentSnapshot{ID: "a1", PendingPermissions: asks}
	}
	again := ask
	again.CreatedAt = ask.CreatedAt.Add(time.Second)
	asked := snap(ask)
	asked.PendingQuestions = []protocol.AgentQuestionRequest{{ID: "q1"}}
	other := snap(ask)
	other.ID = "a2"
	for name, c := range map[string]struct {
		agent       protocol.AgentSnapshot
		allow, deny bool
	}{
		"same":            {snap(ask), true, true},
		"answered":        {snap(), false, false},
		"another request": {snap(liveAsk("p2", "git status")), false, false},
		"changed command": {snap(liveAsk("p1", "git push")), false, false},
		"asked again":     {snap(again), false, false},
		"two requests":    {snap(ask, liveAsk("p2", "ls")), false, true},
		"and a question":  {asked, false, true},
		"another agent":   {other, false, false},
	} {
		if press.matches(c.agent) != c.allow || deny.matches(c.agent) != c.deny {
			t.Errorf("%s: allow %v, deny %v", name, press.matches(c.agent), deny.matches(c.agent))
		}
	}
	for _, id := range []string{"", "x", "allow/srv/a1/p1", "always/srv/a1/p1/1/x/en", "allow/srv//p1/1/x/en", "allow/srv/a1/p1/!/x/en"} {
		if _, ok := parseLivePress(id); ok {
			t.Errorf("%q parsed as a press", id)
		}
	}
}

// liveButtons returns the actions c offers: those of the notification, or of the buttons on the Lock Screen, which the Dynamic Island has to match.
func liveButtons(c widget.ActivityContent) []string {
	var walk func(v widget.View) []string
	walk = func(v widget.View) (ids []string) {
		var children []widget.View
		switch v := v.(type) {
		case widget.Button:
			return []string{v.Action}
		case widget.Column:
			children = v.Children
		case widget.Row:
			children = v.Children
		}
		for _, child := range children {
			ids = append(ids, walk(child)...)
		}
		return ids
	}
	ids := walk(c.LockScreen)
	if !slices.Equal(ids, walk(c.Bottom)) {
		panic("the Dynamic Island offers other actions than the Lock Screen")
	}
	for _, a := range c.Actions {
		ids = append(ids, a.ID)
	}
	return ids
}

// The command shows, with the buttons, only once the user opted in, and only when all of it can be read; the content stays within ActivityKit's 4 KB.
func TestLiveContent(t *testing.T) {
	l := &LiveState{confirmed: liveNow}
	v := liveView{words: locales.In("en"), lang: "zh-Hans", now: liveNow}
	agent := func(command string) liveAgent {
		return liveAgent{ServerID: "srv-" + strings.Repeat("0", 32), ID: strings.Repeat("a", 36), Title: strings.Repeat("字", liveTitleRunes), Kind: AttentionPermission, Since: liveNow, Asker: protocol.AgentSnapshot{ID: strings.Repeat("a", 36), PendingPermissions: []protocol.AgentPermissionRequest{liveAsk(strings.Repeat("p", 36), command)}}}
	}
	says := func(c widget.ActivityContent) string {
		t.Helper()
		b, err := widget.ActivityState(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	secret := "deploy --token private"
	c := l.content(v, agent(secret), 2)
	if s := says(c); strings.Contains(s, "deploy") || len(liveButtons(c)) != 0 || !strings.Contains(s, "2 more running") || !strings.Contains(c.Body, "as of ") {
		t.Fatalf("content before opting in: %s", s)
	}
	v.approvals = true
	c = l.content(v, agent(secret), 2)
	if s := says(c); !strings.Contains(s, secret) || len(liveButtons(c)) != 2 {
		t.Fatalf("content after opting in: %s", s)
	}
	for _, longest := range []string{strings.Repeat("字", 120), strings.Repeat("<", 120)} {
		says(l.content(v, agent(longest), 12))
	}
	if c := l.content(v, agent(strings.Repeat("x", 120)), 12); len(liveButtons(c)) != 2 {
		t.Fatal("a command of three lines cannot be allowed")
	}
	for _, hidden := range []string{"rm -rf build", "ls\nrm x", "ls \u202egnp.exe", strings.Repeat("x", 121)} {
		c := l.content(v, agent(hidden), 0)
		if b, _ := json.Marshal(hidden); len(liveButtons(c)) != 0 || strings.Contains(says(c), strings.Trim(string(b), `"`)) {
			t.Errorf("%q can be allowed at a glance", hidden)
		}
	}
	sending := agent("ls")
	sending.Answer = liveSending
	if c := l.content(v, sending, 0); len(liveButtons(c)) != 0 || !strings.Contains(c.Body, "Sending") {
		t.Fatalf("an answer on its way: %+v", c)
	}
	l.android = true
	if c := l.content(v, agent("git status"), 0); c.Body != "git status" || len(liveButtons(c)) != 2 || c.LockScreen != nil {
		t.Fatalf("Android content: %+v", c)
	}
	if c := l.content(v, agent(strings.Repeat("x", 41)), 0); len(liveButtons(c)) != 0 {
		t.Fatal("Android offers to allow a command its one line cuts")
	}
}

type liveTest struct {
	t     *testing.T
	app   *nsgotest.App
	state *AppState
	d     *server.Daemon
	cl    *client.Client
}

func startLiveTest(t *testing.T, storage map[string]string) *liveTest {
	t.Helper()
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	l := &liveTest{t: t, d: d, cl: client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})}
	if err := l.cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.cl.Close() })
	if storage == nil {
		storage = map[string]string{}
	}
	storage["kaji.language"] = `{"version":0,"value":"en"}`
	l.app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetLocale("en")
		l.state = NewAppState(cx, BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(storage), nsgotest.LiveActivities(true), nsgotest.Widgets(true))
	l.app.WaitUntil(15*time.Second, func() bool {
		return l.state.ConnStatus.GetUntracked() == "connected" && l.state.Home.directoryReady
	})
	return l
}

func (l *liveTest) ask(title string) protocol.AgentSnapshot {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := l.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: l.t.TempDir(), Title: title, InitialAgent: &protocol.AgentConfig{Provider: "demo", Title: title}, InitialPrompt: "Run shell verification with permission"})
	if err != nil || res.Agent == nil {
		l.t.Fatalf("create workspace: %v", err)
	}
	return *res.Agent
}

func (l *liveTest) pending(id string) int {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := l.cl.GetAgent(ctx, id)
	if err != nil {
		l.t.Fatal(err)
	}
	return len(a.PendingPermissions)
}

// last is the newest activity and what it shows.
func (l *liveTest) last() (nsgotest.ActivityRecord, widget.ActivityContent) {
	all := l.app.LiveActivities()
	if len(all) == 0 {
		return nsgotest.ActivityRecord{}, widget.ActivityContent{}
	}
	r := all[len(all)-1]
	return r, r.Changes[len(r.Changes)-1].Content
}

func (l *liveTest) press(p widget.ActivityPress) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		HandleLivePress(p)
	}()
	l.app.WaitUntil(livePressDeadline+5*time.Second, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

// The activity follows a real daemon's agents: one activity for all, with titles alone until the user opts in, and Allow once answers the request it shows, once.
func TestLiveActivityApproves(t *testing.T) {
	l := startLiveTest(t, nil)
	first, second := l.ask("Check the build"), l.ask("Tidy the changelog")
	l.app.WaitUntil(20*time.Second, func() bool { return l.pending(first.ID) == 1 && l.pending(second.ID) == 1 })
	l.app.WaitUntil(20*time.Second, func() bool {
		_, c := l.last()
		return strings.HasPrefix(c.Body, "Waiting for approval · 1 more running · as of ") && c.Title == "Check the build"
	})
	r, c := l.last()
	if len(l.app.LiveActivities()) != 1 || len(liveButtons(c)) != 0 || strings.Contains(fmt.Sprintf("%+v", c), "git status") {
		t.Fatalf("before opting in: %+v", c)
	}
	if link := ParseAgentDeepLink(c.URL); link == nil || link.AgentID != first.ID || link.ServerID != l.state.ServerInfo.GetUntracked().ServerID {
		t.Fatalf("a tap opens %q", c.URL)
	}

	l.app.Post(func() { _ = l.state.Live.Approvals.Set(true) })
	l.app.WaitUntil(5*time.Second, func() bool { _, c := l.last(); return len(liveButtons(c)) == 2 })
	_, c = l.last()
	allow := liveButtons(c)[1]

	// The same button for a command the user did not read leaves the request alone.
	forged, _ := parseLivePress(allow)
	forged.Operation = liveDigest("git push")
	l.press(widget.ActivityPress{Activity: r.Activity, Action: encodeLivePress(forged)})
	if l.pending(first.ID) != 1 {
		t.Fatal("a press for another command answered the request")
	}

	l.press(widget.ActivityPress{Activity: r.Activity, Action: allow})
	if l.pending(first.ID) != 0 || l.pending(second.ID) != 1 {
		t.Fatalf("after Allow once the first agent waits on %d requests, the second on %d", l.pending(first.ID), l.pending(second.ID))
	}
	l.app.WaitUntil(10*time.Second, func() bool { _, c := l.last(); return c.Title == "Tidy the changelog" && len(liveButtons(c)) == 2 })
	// Pressed twice, it does not reach the request that shows now.
	l.press(widget.ActivityPress{Activity: r.Activity, Action: allow})
	if l.pending(second.ID) != 1 {
		t.Fatal("a second press answered the other agent")
	}

	_, c = l.last()
	l.press(widget.ActivityPress{Activity: r.Activity, Action: liveButtons(c)[0]})
	if l.pending(second.ID) != 0 {
		t.Fatal("Deny did not reach the request")
	}
	l.app.WaitUntil(20*time.Second, func() bool { r, _ := l.last(); return r.End != nil })
	if r, _ := l.last(); len(l.app.LiveActivities()) != 1 || r.End.Final == nil || r.End.Final.Status != "Finished" || !r.End.Final.Timer.IsZero() || r.End.Dismissal == widget.DismissNow {
		t.Fatalf("the activity ended as %+v", r.End)
	}
}

// An answer that does not reach the computer says so, and never that the agent goes on.
func TestLiveActivityUnconfirmed(t *testing.T) {
	l := startLiveTest(t, map[string]string{"kaji.liveActivityApprovals": `{"version":0,"value":true}`})
	l.ask("Check the build")
	l.app.WaitUntil(20*time.Second, func() bool { _, c := l.last(); return len(liveButtons(c)) == 2 })
	r, c := l.last()
	l.d.Close()
	l.press(widget.ActivityPress{Activity: r.Activity, Action: liveButtons(c)[1]})
	l.app.WaitUntil(5*time.Second, func() bool {
		_, c := l.last()
		return strings.HasPrefix(c.Body, "Not confirmed. Open Kaji to answer.") && len(liveButtons(c)) == 0
	})
	after, _ := l.last()
	for _, ch := range after.Changes[len(r.Changes):] {
		if strings.Contains(ch.Content.Body, "Working") {
			t.Fatalf("the activity claims the agent works: %+v", ch.Content)
		}
	}
}

// A press that starts the app has no window to answer through: the activity says so and opens the agent.
func TestLivePressWithoutWindow(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return core.View{} }, nsgotest.LiveActivities(true))
	a, err := widget.StartActivity(LiveActivityKind, widget.ActivityContent{Title: "Check the build"})
	if err != nil {
		t.Fatal(err)
	}
	HandleLivePress(widget.ActivityPress{Activity: a, Action: encodeLivePress(livePress{Allow: true, Server: "srv", Agent: "a1", Permission: "p1", Asked: 1, Operation: "x", Lang: "ja"})})
	got := app.LiveActivities()[0].Changes
	if last := got[len(got)-1].Content; len(got) != 2 || last.Body != locales.In("ja").LiveUnconfirmed() || last.URL != "kaji://h/srv/agent/a1" || len(liveButtons(last)) != 0 {
		t.Fatalf("the activity shows %+v", last)
	}
}

// The activity follows the notification settings: off while they are, and without muted agents unless their prompts may still notify. The widget is the user's own and lists them all, by title.
func TestLiveActivityFollowsSettings(t *testing.T) {
	l := startLiveTest(t, map[string]string{"kaji.liveActivity": `{"version":0,"value":false}`})
	a := l.ask("Check the build")
	l.app.WaitUntil(20*time.Second, func() bool {
		return strings.Contains(fmt.Sprintf("%+v", l.app.Widgets()[LiveWidgetKind]), "Waiting for approval")
	})
	entries := l.app.Widgets()[LiveWidgetKind]
	if shown := fmt.Sprintf("%+v", entries); len(entries) != 2 || entries[1].Date.IsZero() || strings.Contains(shown, "git status") || !strings.Contains(shown, "Check the build") || entries[0].URL == "" {
		t.Fatalf("widget timeline: %s", shown)
	}
	if n := len(l.app.LiveActivities()); n != 0 {
		t.Fatalf("%d activities while the switch is off", n)
	}
	l.app.Post(func() { _ = l.state.Live.Enabled.Set(true) })
	l.app.WaitUntil(5*time.Second, func() bool { r, _ := l.last(); return r.Activity != nil && r.End == nil })

	mute := func(muted bool) {
		if err := l.cl.Call(t.Context(), protocol.MsgAgentMuteSetReq, protocol.AgentMuteRequest{AgentID: a.ID, Muted: muted}, nil); err != nil {
			t.Fatal(err)
		}
	}
	urgent := func(on bool) {
		l.app.Post(func() {
			p := l.state.NotificationPreferences()
			p.MutedAllowUrgent = on
			l.state.SetNotificationPreferences(p)
		})
	}
	urgent(false)
	mute(true)
	l.app.WaitUntil(10*time.Second, func() bool { r, _ := l.last(); return r.End != nil })
	if r, _ := l.last(); r.End.Final != nil {
		t.Fatalf("a muted agent left %+v", r.End.Final)
	}
	urgent(true)
	l.app.WaitUntil(10*time.Second, func() bool { r, _ := l.last(); return r.End == nil })
	l.app.Post(func() {
		p := l.state.NotificationPreferences()
		p.Enabled = false
		l.state.SetNotificationPreferences(p)
	})
	l.app.WaitUntil(5*time.Second, func() bool { r, _ := l.last(); return r.End != nil })
}

// Without word from the computer the time shown stays, and the activity leaves once reconnecting has taken too long.
func TestLiveActivityKeepsTheLastConfirmedTime(t *testing.T) {
	l := startLiveTest(t, nil)
	l.ask("Check the build")
	l.app.WaitUntil(20*time.Second, func() bool { _, c := l.last(); return strings.HasPrefix(c.Body, "Waiting for approval") })
	l.d.Close()
	l.app.WaitUntil(10*time.Second, func() bool { return l.state.ConnStatus.GetUntracked() != "connected" })
	_, before := l.last()
	l.app.Advance(liveRefresh)
	if r, c := l.last(); r.End != nil || c.Body != before.Body {
		t.Fatalf("a minute after the connection dropped the activity says %q (ended: %v), before %q", c.Body, r.End != nil, before.Body)
	}
	l.app.Advance(liveHold + liveRefresh)
	if r, _ := l.last(); r.End == nil || r.End.Final != nil {
		t.Fatalf("long after the connection dropped: %+v", r.End)
	}
}
