//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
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

func liveAsk(id, command string) protocol.SessionPermissionRequest {
	return protocol.SessionPermissionRequest{ID: id, ToolName: "Bash", Command: command, CreatedAt: liveNow.Add(-time.Minute)}
}

// A conversation shows once, with the most urgent state among its sessions; what the user put away does not show.
func TestLiveSessionsOf(t *testing.T) {
	running := func(id, parent, ws string) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: id, Title: "Title " + id, ParentSessionID: parent, WorkspaceID: ws, Status: protocol.SessionStatusRunning, UpdatedAt: liveNow}
	}
	child := running("child", "lead", "w1")
	child.PendingPermissions = []protocol.SessionPermissionRequest{liveAsk("p1", "ls")}
	helper := running("helper", "quiet", "w1")
	quiet := protocol.SessionSnapshot{ID: "quiet", Title: "Quiet lead", WorkspaceID: "w1"}
	later := liveNow.Add(time.Hour)
	list := liveSessionsOf("srv", []protocol.Workspace{{ID: "w1"}, {ID: "w2", SnoozedUntil: &later}, {ID: "w3", Muted: true}},
		[]protocol.SessionSnapshot{running("lead", "", "w1"), child, quiet, helper, running("away", "", "w2"), running("muted", "", "w3"), {ID: "idle", WorkspaceID: "w1"}}, liveNow)
	sortLive(list)
	var got []string
	for _, a := range list {
		got = append(got, fmt.Sprintf("%s %q %d %s %v", a.ID, a.Title, a.Kind, a.Asker.ID, a.Muted))
	}
	want := []string{`lead "Title child" 0 child false`, `quiet "Quiet lead" 5 helper false`, `muted "Title muted" 5 muted true`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("live sessions:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The timer runs from the turn's start as the computer says it, and not at all when it does not: a request, a message or a reconnection during a turn says nothing about its start.
func TestLiveSessionsSince(t *testing.T) {
	began := liveNow.Add(-40 * time.Minute)
	since := func(a protocol.SessionSnapshot) time.Time {
		t.Helper()
		list := liveSessionsOf("srv", nil, []protocol.SessionSnapshot{a}, liveNow)
		if len(list) != 1 {
			t.Fatalf("live sessions: %+v", list)
		}
		return list[0].Since
	}
	a := protocol.SessionSnapshot{ID: "a", Status: protocol.SessionStatusRunning, ActiveTurnID: "t1", TurnStartedAt: &began, UpdatedAt: liveNow}
	if got := since(a); !got.Equal(began) {
		t.Fatalf("since %v, want the turn's start %v", got, began)
	}
	ahead := liveNow.Add(time.Minute)
	a.TurnStartedAt = &ahead
	if got := (liveSession{Kind: AttentionWorking, Since: since(a)}).timer(liveNow); !got.Equal(liveNow) {
		t.Fatalf("a computer whose clock runs ahead has the timer count down to %v", got)
	}
	a.TurnStartedAt = nil
	asking := a
	asking.PendingPermissions = []protocol.SessionPermissionRequest{liveAsk("p1", "ls")}
	if got := since(asking); !got.Equal(asking.PendingPermissions[0].CreatedAt) {
		t.Fatalf("a request waits since %v", got)
	}
	if got := since(a); !got.IsZero() {
		t.Fatalf("a turn whose computer does not say when it started runs since %v", got)
	}
}

// A press answers only the request it was drawn for: not another one, not one whose command changed, and with Allow once not one that came with company.
func TestLivePressMatches(t *testing.T) {
	ask := liveAsk("p1", "git status")
	press := livePress{Allow: true, Server: "srv", Session: "a1", Permission: "p1", Asked: ask.CreatedAt.UnixNano(), Operation: liveDigest("git status")}
	if back, ok := parseLivePress(encodeLivePress(press)); !ok || back != press {
		t.Fatalf("the press came back as %+v", back)
	}
	deny := press
	deny.Allow = false
	snap := func(asks ...protocol.SessionPermissionRequest) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: "a1", PendingPermissions: asks}
	}
	again := ask
	again.CreatedAt = ask.CreatedAt.Add(time.Second)
	asked := snap(ask)
	asked.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q1"}}
	other := snap(ask)
	other.ID = "a2"
	for name, c := range map[string]struct {
		session     protocol.SessionSnapshot
		allow, deny bool
	}{
		"same":            {snap(ask), true, true},
		"answered":        {snap(), false, false},
		"another request": {snap(liveAsk("p2", "git status")), false, false},
		"changed command": {snap(liveAsk("p1", "git push")), false, false},
		"asked again":     {snap(again), false, false},
		"two requests":    {snap(ask, liveAsk("p2", "ls")), false, true},
		"and a question":  {asked, false, true},
		"another session": {other, false, false},
	} {
		if press.matches(c.session) != c.allow || deny.matches(c.session) != c.deny {
			t.Errorf("%s: allow %v, deny %v", name, press.matches(c.session), deny.matches(c.session))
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
	l := &LiveState{}
	v := liveView{words: locales.In("en"), lang: "zh-Hans", now: liveNow}
	session := func(command string) liveSession {
		return liveSession{ServerID: "srv-" + strings.Repeat("0", 32), ID: strings.Repeat("a", 36), Title: strings.Repeat("字", liveTitleRunes), Kind: AttentionPermission, Since: liveNow, Confirmed: liveNow, Asker: protocol.SessionSnapshot{ID: strings.Repeat("a", 36), PendingPermissions: []protocol.SessionPermissionRequest{liveAsk(strings.Repeat("p", 36), command)}}}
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
	c := l.content(v, session(secret), 2)
	if s := says(c); strings.Contains(s, "deploy") || len(liveButtons(c)) != 0 || !strings.Contains(s, "2 more running") || !strings.Contains(c.Body, "as of ") {
		t.Fatalf("content before opting in: %s", s)
	}
	v.approvals = true
	c = l.content(v, session(secret), 2)
	if s := says(c); !strings.Contains(s, "Bash - "+secret) || len(liveButtons(c)) != 2 {
		t.Fatalf("content after opting in, %d bytes: %s", len(s), s)
	}
	// JSON escapes these to six bytes each, and then the content may do without the buttons.
	says(l.content(v, session(strings.Repeat("<", 40)), 12))
	for _, longest := range []string{strings.Repeat("字", 16), strings.Repeat("x", 33)} {
		if c := l.content(v, session(longest), 12); len(liveButtons(c)) != 2 {
			t.Fatalf("a command of one line cannot be allowed: %s", says(c))
		}
	}
	for _, hidden := range []string{"rm -rf build", "ls\nrm x", "ls \u202egnp.exe", strings.Repeat("x", 34), strings.Repeat("漢", 17)} {
		c := l.content(v, session(hidden), 0)
		if b, _ := json.Marshal(hidden); len(liveButtons(c)) != 0 || strings.Contains(says(c), strings.Trim(string(b), `"`)) {
			t.Errorf("%q can be allowed at a glance", hidden)
		}
	}
	// What the line cannot say in full is not offered: what is done to a file, what another tool makes of its argument, and why auto mode wants the user to look.
	flagged := liveAsk("p1", "cat notes.md")
	flagged.AutoReview = &protocol.AutoReview{Decision: protocol.AutoReviewAsk, Source: protocol.AutoReviewSourcePolicy, Reason: protocol.AutoReviewCodeCredentialPath}
	for name, p := range map[string]protocol.SessionPermissionRequest{
		"a write":     {ID: "p1", ToolName: "Write", FilePath: "notes.md", CreatedAt: liveNow},
		"an MCP path": {ID: "p1", ToolName: "mcp__github__delete_file", FilePath: "notes.md", CreatedAt: liveNow},
		"an MCP tool": {ID: "p1", ToolName: "mcp__shop__order", Command: "notes.md", CreatedAt: liveNow},
		"a flagged":   flagged,
	} {
		a := session("")
		a.Asker.PendingPermissions = []protocol.SessionPermissionRequest{p}
		if c := l.content(v, a, 0); len(liveButtons(c)) != 0 || strings.Contains(says(c), "notes.md") {
			t.Errorf("%s request can be allowed at a glance: %s", name, says(c))
		}
	}
	sending := session("ls")
	sending.Answer = liveSending
	if c := l.content(v, sending, 0); len(liveButtons(c)) != 0 || !strings.Contains(c.Body, "Sending") {
		t.Fatalf("an answer on its way: %+v", c)
	}
	// iOS cuts an activity off at 160 points, so beside the buttons nothing wraps or grows with the user's text size.
	var bounded func(v widget.View)
	bounded = func(v widget.View) {
		st := widget.Style{}
		switch v := v.(type) {
		case widget.Column:
			for _, child := range v.Children {
				bounded(child)
			}
			return
		case widget.Row:
			for _, child := range v.Children {
				bounded(child)
			}
			return
		case widget.Button:
			for _, child := range v.Children {
				bounded(child)
			}
			return
		case widget.Text:
			st = v.Style
		case widget.Date:
			st = v.Style
		case widget.Symbol:
			if st = v.Style; st.TextStyle == widget.NoTextStyle && st.FontSize > 0 {
				return
			}
		}
		if st.TextStyle != widget.NoTextStyle || st.FontSize == 0 || st.MaxLines != 1 {
			t.Errorf("%+v can make the activity taller than iOS shows", v)
		}
	}
	c = l.content(v, session("git status"), 2)
	bounded(c.LockScreen)
	if center, ok := c.Center.(widget.Text); !ok || center.Style.FontSize == 0 || center.Style.MaxLines == 0 {
		t.Errorf("%+v can make the Dynamic Island taller than iOS shows", c.Center)
	}
	bounded(c.Bottom)
	unknown := session("git status")
	unknown.Since = time.Time{}
	if c := l.content(v, unknown, 0); !c.Timer.IsZero() || strings.Contains(says(c), `"timer"`) {
		t.Fatalf("a timer without a start: %s", says(c))
	}
	l.android = true
	// Its title keeps, in the one line it has, when the computer said so and until when the buttons work.
	c = l.content(v, session("git status"), 0)
	if rest := " · " + liveNow.Local().Format("15:04") + " · while Kaji runs"; c.Body != "Bash - git status" || len(liveButtons(c)) != 2 || c.LockScreen != nil || !strings.HasPrefix(c.Title, "字") || !strings.HasSuffix(c.Title, rest) || liveColumns.StringWidth(c.Title) > liveCommandWidth {
		t.Fatalf("Android content: %+v", c)
	}
	if c := l.content(v, session(strings.Repeat("x", 34)), 0); len(liveButtons(c)) != 0 {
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

// startLiveDaemon starts a daemon and the client of another device of the user's.
func startLiveDaemon(t *testing.T) *liveTest {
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
	return l
}

func startLiveTest(t *testing.T, storage map[string]string) *liveTest {
	t.Helper()
	l := startLiveDaemon(t)
	l.start(storage, nil, nil)
	return l
}

// start starts the app with storage, and runs before and after around the making of its state, and waits until it is connected.
func (l *liveTest) start(storage map[string]string, before, after func(cx *core.Scope)) {
	t := l.t
	t.Helper()
	url := l.d.WSURL()
	if storage == nil {
		storage = map[string]string{}
	}
	storage["kaji.language"] = `{"version":0,"value":"en"}`
	l.app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetLocale("en")
		if before != nil {
			before(cx)
		}
		l.state = NewAppState(cx, BootOptions{DaemonURL: url, SkipFirstRun: true})
		if after != nil {
			after(cx)
		}
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(storage), nsgotest.LiveActivities(true), nsgotest.Widgets(true))
	l.app.WaitUntil(15*time.Second, func() bool {
		return l.state.ConnStatus.GetUntracked() == "connected" && l.state.Home.directoryReady
	})
}

func (l *liveTest) ask(title string) protocol.SessionSnapshot {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := l.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: l.t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Title: title}, InitialPrompt: "Run shell verification with permission"})
	if err != nil || res.Session == nil {
		l.t.Fatalf("create workspace: %v", err)
	}
	return *res.Session
}

func (l *liveTest) pending(id string) int {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := l.cl.GetSession(ctx, id)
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

// The activity follows a real daemon's sessions: one activity for all, with titles alone until the user opts in, and Allow once answers the request it shows, once.
func TestLiveActivityApproves(t *testing.T) {
	l := startLiveTest(t, nil)
	// The one that has waited longest shows, so the first asks before the second starts.
	first := l.ask("Check the build")
	l.app.WaitUntil(20*time.Second, func() bool { return l.pending(first.ID) == 1 })
	second := l.ask("Tidy the changelog")
	l.app.WaitUntil(20*time.Second, func() bool { return l.pending(second.ID) == 1 })
	l.app.WaitUntil(20*time.Second, func() bool {
		_, c := l.last()
		return strings.HasPrefix(c.Body, "Waiting for approval · 1 more running · as of ") && c.Title == "Check the build"
	})
	r, c := l.last()
	if len(l.app.LiveActivities()) != 1 || len(liveButtons(c)) != 0 || strings.Contains(fmt.Sprintf("%+v", c), "git status") {
		t.Fatalf("before opting in: %+v", c)
	}
	if link := ParseSessionDeepLink(c.URL); link == nil || link.SessionID != first.ID || link.ServerID != l.state.ServerInfo.GetUntracked().ServerID {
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
		t.Fatalf("after Allow once the first session waits on %d requests, the second on %d", l.pending(first.ID), l.pending(second.ID))
	}
	l.app.WaitUntil(10*time.Second, func() bool { _, c := l.last(); return c.Title == "Tidy the changelog" && len(liveButtons(c)) == 2 })
	// Pressed twice, it does not reach the request that shows now.
	l.press(widget.ActivityPress{Activity: r.Activity, Action: allow})
	if l.pending(second.ID) != 1 {
		t.Fatal("a second press answered the other session")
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

// An answer that does not reach the computer says so, and never that the session goes on.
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
			t.Fatalf("the activity claims the session works: %+v", ch.Content)
		}
	}
}

// A session read during its turn does not replace the one its computer pushed since, on the active computer or beside it.
func TestLivePressKeepsNewerSessions(t *testing.T) {
	l := startLiveTest(t, nil)
	now := protocol.SessionSnapshot{ID: "a1", Status: protocol.SessionStatusIdle, Sequence: 1 << 40}
	old := now
	old.Status, old.Sequence = protocol.SessionStatusRunning, now.Sequence-1
	status := func(list []protocol.SessionSnapshot) protocol.SessionStatus {
		if i := slices.IndexFunc(list, func(a protocol.SessionSnapshot) bool { return a.ID == "a1" }); i >= 0 {
			return list[i].Status
		}
		return ""
	}
	l.app.Post(func() {
		s := l.state
		s.upsertSession(now)
		s.RemoteSessions.Set(map[string]RemoteHost{"far": {ID: "far", ServerID: "far-server", Sessions: []protocol.SessionSnapshot{now}}})
		for _, server := range []string{s.ServerInfo.GetUntracked().ServerID, "far-server"} {
			s.Live.target(server).apply(old)
		}
	})
	l.app.Settle()
	if a, b := status(l.state.Sessions.GetUntracked()), status(l.state.RemoteSessions.GetUntracked()["far"].Sessions); a != protocol.SessionStatusIdle || b != protocol.SessionStatusIdle {
		t.Fatalf("an older reply left the sessions %q and %q", a, b)
	}
}

// A press that starts the app has no window to answer through: the activity says so and opens the session.
func TestLivePressWithoutWindow(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return core.View{} }, nsgotest.LiveActivities(true))
	a, err := widget.StartActivity(LiveActivityKind, widget.ActivityContent{Title: "Check the build"})
	if err != nil {
		t.Fatal(err)
	}
	HandleLivePress(widget.ActivityPress{Activity: a, Action: encodeLivePress(livePress{Allow: true, Server: "srv", Session: "a1", Permission: "p1", Asked: 1, Operation: "x", Lang: "ja"})})
	got := app.LiveActivities()[0].Changes
	if last := got[len(got)-1].Content; len(got) != 2 || last.Body != locales.In("ja").LiveUnconfirmed() || last.URL != "kaji://h/srv/session/a1" || len(liveButtons(last)) != 0 {
		t.Fatalf("the activity shows %+v", last)
	}
}

// The activity follows the notification settings: off while they are, and without muted sessions unless their prompts may still notify. The widget is the user's own and lists them all, by title.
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
	// A small widget opens the session, and a medium one a new conversation as well.
	if medium := fmt.Sprintf("%+v", entries[0].Families[widget.Medium]); entries[0].URL == composeLink || !strings.Contains(medium, composeLink) {
		t.Fatalf("the widget opens %q, a medium one shows %s", entries[0].URL, medium)
	}
	if n := len(l.app.LiveActivities()); n != 0 {
		t.Fatalf("%d activities while the switch is off", n)
	}
	l.app.Post(func() { _ = l.state.Live.Enabled.Set(true) })
	l.app.WaitUntil(5*time.Second, func() bool { r, _ := l.last(); return r.Activity != nil && r.End == nil })

	mute := func(muted bool) {
		if err := l.cl.Call(t.Context(), protocol.MsgSessionMuteSetReq, protocol.SessionMuteRequest{SessionID: a.ID, Muted: muted}, nil); err != nil {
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
		t.Fatalf("a muted session left %+v", r.End.Final)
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

// lifecycle moves the app to the background or back.
func (l *liveTest) lifecycle(to core.Lifecycle) {
	l.app.SetEnvironment(core.Environment{Idiom: core.IdiomPhone, Lifecycle: to})
}

// pressAway starts a press and leaves it on its way.
func (l *liveTest) pressAway(p widget.ActivityPress) (settled func() bool) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		HandleLivePress(p)
	}()
	return func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
}

// A computer beside the active one that drops keeps its session on the activity, with the time it last vouched for it, and says when an answer did not reach it. The widget never takes its silence for no sessions.
func TestLiveActivityLinkedComputerDrops(t *testing.T) {
	l := startLiveTest(t, map[string]string{"kaji.liveActivityApprovals": `{"version":0,"value":true}`})
	far := startLiveDaemon(t)
	l.app.Post(func() {
		l.state.Hosts.Set(append(slices.Clone(l.state.Hosts.GetUntracked()), HostEntry{ID: "far", Name: "Build box", URL: far.d.WSURL()}))
		l.state.SyncBackgroundHosts()
	})
	a := far.ask("Check the build")
	l.app.WaitUntil(20*time.Second, func() bool { _, c := l.last(); return c.Title == "Check the build" && len(liveButtons(c)) == 2 })
	r, before := l.last()
	if link := ParseSessionDeepLink(before.URL); link == nil || link.SessionID != a.ID {
		t.Fatalf("a tap opens %q", before.URL)
	}
	if got := l.state.Live.memory.GetUntracked().Hosts; len(got) != 1 || got[far.cl.ServerInfo().ServerID] != "far" {
		t.Fatalf("the next run is told of the computers %v", got)
	}
	far.d.Close()
	l.app.WaitUntil(10*time.Second, func() bool {
		h, ok := l.state.RemoteSessions.GetUntracked()["far"]
		return ok && h.Status == RemoteOffline
	})
	// The active computer goes on vouching for its own lists, and only for those.
	// The reply may arrive while the clock still advances, so any time after the drop counts.
	dropped := liveTime(l.state)
	l.app.Advance(liveRefresh)
	l.app.WaitUntil(5*time.Second, func() bool {
		return l.state.Live.hosts[l.state.ServerInfo.GetUntracked().ServerID].confirmed.After(dropped)
	})
	if r, c := l.last(); r.End != nil || c.Body != before.Body || len(liveButtons(c)) != 2 {
		t.Fatalf("after the computer dropped the activity says %q (ended: %v), before %q", c.Body, r.End != nil, before.Body)
	}

	l.lifecycle(core.LifecycleBackground)
	l.press(widget.ActivityPress{Activity: r.Activity, Action: liveButtons(before)[1]})
	unconfirmed := func() bool {
		r, c := l.last()
		return r.End == nil && strings.HasPrefix(c.Body, "Not confirmed. Open Kaji to answer.") && len(liveButtons(c)) == 0
	}
	l.app.WaitUntil(5*time.Second, unconfirmed)
	l.app.Advance(liveHold + 2*liveRefresh)
	if !unconfirmed() {
		_, c := l.last()
		t.Fatalf("while Kaji stays closed the activity says %q", c.Body)
	}
	l.lifecycle(core.LifecycleActive)
	l.app.WaitUntil(5*time.Second, func() bool { r, _ := l.last(); return r.End != nil })
	if shown := fmt.Sprintf("%+v", l.app.Widgets()[LiveWidgetKind]); strings.Contains(shown, "No sessions running") || !strings.Contains(shown, "Check the build") {
		t.Fatalf("the widget says %s", shown)
	}
}

// The system may suspend the app after its connection dropped and wake it for a press much later: the answer still shows what became of it. Opening Kaji meanwhile offers no second one.
func TestLivePressAfterSuspension(t *testing.T) {
	l := startLiveTest(t, map[string]string{"kaji.liveActivityApprovals": `{"version":0,"value":true}`})
	l.ask("Check the build")
	l.app.WaitUntil(20*time.Second, func() bool { _, c := l.last(); return len(liveButtons(c)) == 2 })
	r, c := l.last()
	l.lifecycle(core.LifecycleBackground)
	l.d.Close()
	l.app.WaitUntil(10*time.Second, func() bool { return l.state.ConnStatus.GetUntracked() != "connected" })
	l.app.Clock.Jump(10 * time.Minute)
	settled := l.pressAway(widget.ActivityPress{Activity: r.Activity, Action: liveButtons(c)[1]})
	sending := func() bool {
		r, c := l.last()
		return r.End == nil && strings.HasPrefix(c.Body, "Sending") && len(liveButtons(c)) == 0
	}
	l.app.WaitUntil(5*time.Second, sending)
	l.lifecycle(core.LifecycleActive)
	l.app.Advance(time.Second)
	if _, c := l.last(); !sending() {
		t.Fatalf("opened while the answer is on its way, the activity says %q with %d buttons", c.Body, len(liveButtons(c)))
	}
	l.app.WaitUntil(livePressDeadline+5*time.Second, settled)
	l.app.WaitUntil(5*time.Second, func() bool { _, c := l.last(); return strings.HasPrefix(c.Body, "Not confirmed") })
	// Kaji is open: nothing else would clear the message.
	l.app.Advance(liveRefresh)
	l.app.WaitUntil(5*time.Second, func() bool { r, c := l.last(); return r.End != nil || !strings.HasPrefix(c.Body, "Not confirmed") })
}

func (l *liveTest) widgetSays(text string) bool {
	return strings.Contains(fmt.Sprintf("%+v", l.app.Widgets()[LiveWidgetKind]), text)
}

// startLeft starts an activity as an earlier run of the app left it.
func startLeft(t *testing.T, title string) {
	if _, err := widget.StartActivity(LiveActivityKind, widget.ActivityContent{Title: title}); err != nil {
		t.Error(err)
	}
}

// After a start, a computer whose sessions an earlier run followed and that has not answered is not taken for one without sessions: the activity stays while it may still answer, and the widget does not say that none runs as long as it is saved.
func TestLiveActivityAwaitsTheOtherComputers(t *testing.T) {
	l := startLiveDaemon(t)
	l.start(map[string]string{"kaji.liveActivityMemory": `{"version":0,"value":{"hosts":{"far-server":"host-12345678"}}}`},
		func(*core.Scope) { startLeft(t, "Check the build") },
		func(*core.Scope) {
			l.state.Hosts.Set(append(slices.Clone(l.state.Hosts.GetUntracked()), HostEntry{ID: "host-12345678", Name: "Build box", URL: "ws://127.0.0.1:1/ws"}))
		})
	l.app.Advance(liveRefresh)
	if r, c := l.last(); len(l.app.LiveActivities()) != 1 || r.End != nil || c.Title != "Check the build" || l.widgetSays("No sessions running") {
		t.Fatalf("before the other computer answered: %+v, widget %+v", r, l.app.Widgets())
	}
	l.app.Advance(liveHold + liveRefresh)
	if r, _ := l.last(); r.End == nil || l.widgetSays("No sessions running") {
		t.Fatalf("while the other computer is out of reach: %+v, widget %+v", r, l.app.Widgets())
	}
	if got := l.state.Live.memory.GetUntracked().Hosts["far-server"]; got != "host-12345678" {
		t.Fatalf("the next run is told of host %q", got)
	}
	l.app.Post(func() { l.state.Hosts.Set(l.state.Hosts.GetUntracked()[:1]) })
	l.app.WaitUntil(5*time.Second, func() bool { return l.widgetSays("No sessions running") })
}

// The buttons of an Android notification reach only the run that posted it, so the next one takes it away, also when Android lists it late, and posts its own.
func TestLiveNotificationOfAnEarlierRun(t *testing.T) {
	l := startLiveDaemon(t)
	l.start(map[string]string{"kaji.liveActivityApprovals": `{"version":0,"value":true}`},
		func(*core.Scope) { startLeft(t, "Left") },
		func(*core.Scope) { l.state.Live.android = true })
	l.ask("Check the build")
	l.app.WaitUntil(20*time.Second, func() bool { _, c := l.last(); return len(liveButtons(c)) == 2 })
	if all := l.app.LiveActivities(); len(all) != 2 || all[0].End == nil || all[0].End.Final != nil || all[0].End.Dismissal != widget.DismissNow {
		t.Fatalf("the notifications: %+v", all)
	}
	l.app.Post(func() { startLeft(t, "Listed late") })
	l.app.Advance(liveRefresh)
	if all := l.app.LiveActivities(); len(all) != 3 || all[1].End != nil || all[2].End == nil {
		t.Fatalf("the notifications after a late one: %+v", all)
	}
}

// An activity the user swiped away stays away until nothing runs or the setting is turned on again; one that iOS ended after its hours starts anew.
func TestLiveActivityEndedElsewhere(t *testing.T) {
	l := startLiveTest(t, nil)
	l.ask("Check the build")
	runs := func(n int) func() bool {
		return func() bool { r, _ := l.last(); return len(l.app.LiveActivities()) == n && r.End == nil }
	}
	l.app.WaitUntil(20*time.Second, runs(1))
	gone := func() {
		r, _ := l.last()
		if err := r.Activity.End(nil, widget.DismissNow); err != nil {
			t.Fatal(err)
		}
		l.app.Advance(liveRefresh)
	}
	gone()
	l.app.WaitUntil(5*time.Second, func() bool { return l.state.Live.dismissed })
	l.app.Advance(liveRefresh)
	if n := len(l.app.LiveActivities()); n != 1 {
		t.Fatalf("%d activities after the user swiped one away", n)
	}
	for _, on := range []bool{false, true} {
		l.app.Post(func() { _ = l.state.Live.Enabled.Set(on) })
		l.app.Settle()
	}
	l.app.WaitUntil(5*time.Second, runs(2))
	l.app.Clock.Jump(liveLimit)
	gone()
	l.app.WaitUntil(5*time.Second, runs(3))
}

// The outcome of an answer shows however late the UI goroutine gets to it, which here is the test's.
func TestLiveAnswerOutlastsASlowInterface(t *testing.T) {
	l := startLiveTest(t, nil)
	live := l.state.Live
	begun := make(chan bool, 1)
	go func() { begun <- live.begin(t.Context(), "k") }()
	l.app.WaitUntil(5*time.Second, func() bool { return len(begun) == 1 })
	if !<-begun || live.answers.GetUntracked()["k"] != liveSending {
		t.Fatal("the answer is not on its way")
	}
	settled := make(chan struct{})
	go func() {
		defer close(settled)
		live.settle("k", liveUnconfirmed)
	}()
	<-settled
	l.app.Settle()
	if got := live.answers.GetUntracked()["k"]; got != liveUnconfirmed {
		t.Fatalf("the answer is at %d", got)
	}
}

// expiring is a context whose deadline passes after it was first asked.
type expiring struct {
	context.Context
	asked atomic.Bool
}

func (c *expiring) Err() error {
	if c.asked.Swap(true) {
		return context.DeadlineExceeded
	}
	return nil
}

// A press whose deadline passes as it is taken in leaves the request to be answered again.
func TestLiveAnswerExpiresAsItBegins(t *testing.T) {
	l := startLiveTest(t, nil)
	live := l.state.Live
	begun := make(chan bool, 1)
	go func() { begun <- live.begin(&expiring{Context: t.Context()}, "k") }()
	l.app.WaitUntil(5*time.Second, func() bool { return len(begun) == 1 })
	l.app.Settle()
	if <-begun || live.answers.GetUntracked()["k"] != liveIdle {
		t.Fatalf("the answer is at %d", live.answers.GetUntracked()["k"])
	}
}

// A link to a session on a computer added by address, which the app knows by the host's own ID until it has answered, opens after a cold start: once the computer answers beside the last used one, or at once, and without the last used one, when the activity followed it before.
func TestSessionLinkOpensAfterAColdStart(t *testing.T) {
	for name, followed := range map[string]bool{"answers": false, "followed before": true} {
		t.Run(name, func(t *testing.T) {
			l, far := startLiveDaemon(t), startLiveDaemon(t)
			a, server := far.ask("Check the build"), far.cl.ServerInfo().ServerID
			storage := map[string]string{}
			if followed {
				storage["kaji.liveActivityMemory"] = `{"version":0,"value":{"hosts":{"` + server + `":"host-12345678"}}}`
				l.d.Close()
			}
			l.start(storage, nil, func(cx *core.Scope) {
				l.state.Hosts.Set(append(slices.Clone(l.state.Hosts.GetUntracked()), HostEntry{ID: "host-12345678", Name: "Build box", URL: far.d.WSURL()}))
				l.state.WatchPendingSessionLinks(cx)
				l.state.OpenSessionDeepLink(SessionDeepLink{ServerID: server, SessionID: a.ID})
			})
			l.app.WaitUntil(20*time.Second, func() bool { return l.state.SelectedSessionID.GetUntracked() == a.ID })
			if host := l.state.ActiveHostID.GetUntracked(); host != "host-12345678" || l.state.Lifecycle.pendingSessionLink.GetUntracked() != nil {
				t.Fatalf("opened on host %q, link still waiting: %v", host, l.state.Lifecycle.pendingSessionLink.GetUntracked() != nil)
			}
		})
	}
}

// A link that found no session does not pull the user back later: it goes when they open something else, and after a while.
func TestSessionLinkGivesUp(t *testing.T) {
	l := startLiveDaemon(t)
	l.start(nil, nil, func(cx *core.Scope) { l.state.WatchPendingSessionLinks(cx) })
	waits := func() bool { return l.state.Lifecycle.pendingSessionLink.GetUntracked() != nil }
	open := func() {
		l.app.Post(func() { l.state.OpenSessionDeepLink(SessionDeepLink{ServerID: "elsewhere", SessionID: "a1"}) })
		l.app.Settle()
		if !waits() {
			t.Fatal("the link does not wait for its computer")
		}
	}
	open()
	l.app.Post(func() { l.state.SelectedSessionID.Set("another") })
	l.app.Settle()
	if waits() {
		t.Fatal("the link outlasts the user's choice of another session")
	}
	open()
	l.app.Advance(sessionLinkWait + time.Second)
	if waits() {
		t.Fatal("the link waits for good")
	}
}

func TestProviderIndexAndDesignDigestCacheInvalidation(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	s.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "claude", Label: "Claude", Enabled: true},
		{Provider: "everyapi-claude", Label: "Claude (EveryAPI)", Extends: "claude", Enabled: true},
	})
	if got := s.ProviderExtends("everyapi-claude"); got != "claude" {
		t.Fatalf("ProviderExtends = %q, want claude", got)
	}
	if p := s.ProviderByID("claude"); p == nil || p.Label != "Claude" {
		t.Fatalf("ProviderByID = %+v", p)
	}
	// Replace Providers slice; index must immediately reflect updates.
	s.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "claude", Label: "Claude v2", Enabled: true},
		{Provider: "custom-codex", Label: "Custom Codex", Extends: "codex", Enabled: true},
	})
	if got := s.ProviderExtends("everyapi-claude"); got != "" {
		t.Fatalf("stale ProviderExtends = %q", got)
	}
	if got := s.ProviderExtends("custom-codex"); got != "codex" {
		t.Fatalf("new ProviderExtends = %q, want codex", got)
	}

	// Verify NewDelivery digest cache tracks content changes and matches exact Key format.
	s.ActiveHostID.Set("local")
	s.SelectedWorkspaceID.Set("ws-1")
	d1 := s.NewDelivery("designs/a.html", "<html>v1</html>")
	d1Again := s.NewDelivery("designs/a.html", "<html>v1</html>")
	d2 := s.NewDelivery("designs/a.html", "<html>v2</html>")
	if d1.Digest != d1Again.Digest || d1.Digest == d2.Digest {
		t.Fatalf("digests d1=%q d1Again=%q d2=%q", d1.Digest, d1Again.Digest, d2.Digest)
	}
	wantKey := fmt.Sprintf("%q/%q/%q/%s", d1.Host, d1.Workspace, d1.Source, d1.Digest)
	if d1.Key() != wantKey {
		t.Fatalf("Key() = %q, want %q", d1.Key(), wantKey)
	}
}

func BenchmarkProviderByIDAndExtends(b *testing.B) {
	s, _ := newBenchAppState(b)
	provs := make([]protocol.ProviderSnapshotEntry, 16)
	for i := range provs {
		provs[i] = protocol.ProviderSnapshotEntry{
			Provider: fmt.Sprintf("provider-%02d", i),
			Label:    fmt.Sprintf("Provider %d", i),
			Extends:  "claude",
			Enabled:  true,
		}
	}
	s.Providers.Set(provs)
	ids := []string{"provider-00", "provider-07", "provider-15", "unknown"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := ids[i&3]
		_ = s.ProviderByID(id)
		_ = s.ProviderExtends(id)
	}
}

func BenchmarkNewDelivery_CachedHTML64KB(b *testing.B) {
	s, _ := newBenchAppState(b)
	s.ActiveHostID.Set("local")
	s.SelectedWorkspaceID.Set("ws-1")
	html := "<html><body>" + strings.Repeat("<div class=\"card\">Design preview payload content</div>\n", 1200) + "</body></html>"
	// Warm once.
	_ = s.NewDelivery("designs/app.html", html)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		d := s.NewDelivery("designs/app.html", html)
		if d.Digest == "" {
			b.Fatal("empty digest")
		}
	}
}

func BenchmarkLiveSessionsOf_200WS_500Sessions(b *testing.B) {
	now := time.Now().UTC()
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%03d", i)}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		status := protocol.SessionStatusIdle
		if i%50 == 0 {
			status = protocol.SessionStatusRunning
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%03d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%200),
			Title:       fmt.Sprintf("Session %d", i),
			Provider:    "claude",
			Status:      status,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := liveSessionsOf("srv-1", workspaces, sessions, now)
		if len(got) != 10 {
			b.Fatalf("len=%d", len(got))
		}
	}
}
