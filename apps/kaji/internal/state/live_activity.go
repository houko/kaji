package state

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/mattn/go-runewidth"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// LiveActivityKind names the one Live Activity Kaji keeps.
	LiveActivityKind = "sessions"
	// liveRefresh is how often a running app confirms the activity is still true, and so moves the time it shows.
	liveRefresh = time.Minute
	// liveStale is how long content counts as current without a refresh. Nothing updates the activity or a widget once the system suspends the app.
	liveStale = 15 * time.Minute
	// liveHold is how long a lost connection leaves the activity as it is, for the app to reconnect.
	liveHold = 2 * time.Minute
	// liveFinal is how long the last state stays on the Lock Screen once nothing runs.
	liveFinal = 5 * time.Minute
	// liveLimit is how long iOS keeps an activity: it then ends it by itself.
	liveLimit = 8 * time.Hour
)

// LiveState mirrors the sessions that run on the connected computers to the system: one Live Activity (an ongoing notification on Android) for the most urgent, and the Home Screen widgets. The UI goroutine owns it.
type LiveState struct {
	app *AppState
	// Enabled is the user's switch for the activity.
	Enabled *core.Persisted[bool]
	// Approvals lets the activity show the command a permission is about, with Allow once and Deny. Off by default: the Lock Screen then shows titles only.
	Approvals *core.Persisted[bool]
	// Supported is whether the device has Live Activities or their Android counterpart.
	Supported bool
	// android draws the activity from its fields alone, in a notification's one line of text.
	android bool

	tick    *core.Signal[int]
	answers *core.Signal[map[string]livePhase]
	// hosts holds the computers by server ID.
	hosts  map[string]*liveHost
	memory *core.Persisted[liveMemory]
	// unheard holds the computers that had sessions at work when an earlier run of the app ended and have not answered in this one, as liveMemory.Hosts.
	unheard map[string]string
	// readyAt is when the first computer answered in this run.
	readyAt time.Time
	// lostAt is since when no computer is online, zero while one is.
	lostAt time.Time
	// passed is when the last pass ran.
	passed time.Time

	adopted bool
	// known holds the IDs of the activities this run started, took over or ended.
	known       map[string]bool
	activity    *widget.Activity
	shown       widget.ActivityContent
	shownKey    liveActivityKey
	hasShownKey bool
	// shortcuts is the app icon's menu as the system has it from this run.
	shortcuts    []core.Shortcut
	hasShortcuts bool
	// dismissed is set once the user swiped the activity away: it stays away until nothing runs.
	dismissed bool
	// seen holds the conversations the activity followed, whose end it may tell.
	seen map[string]bool

	widgetShown  []widget.Entry
	widgetKey    liveWidgetKey
	hasWidgetKey bool
	widgetAt     time.Time
}

// liveActivityKey is a comparable fingerprint of every field that determines widget.ActivityContent
// (excluding Stale), allowing publishActivity to skip building widget view trees and reflect.DeepEqual on unchanged passes.
type liveActivityKey struct {
	serverID       string
	id             string
	title          string
	kind           AttentionKind
	answer         livePhase
	others         int
	confirmedClock int
	timerUnixNano  int64
	hasTimer       bool
	op             string
	allow          string
	deny           string
	lang           string
	android        bool
}

type liveWidgetRowKey struct {
	serverID      string
	id            string
	title         string
	kind          AttentionKind
	timerUnixNano int64
	hasTimer      bool
}

// liveWidgetKey is a comparable fingerprint of the time-independent bare widget entry,
// allowing publishWidget to skip rebuilding Small+Medium widget trees and reflect.DeepEqual on unchanged passes.
type liveWidgetKey struct {
	lang  string
	count int
	rows  [liveWidgetRows]liveWidgetRowKey
}

// liveMemory is what the next run of the app has to know of this one, as the activity and the widgets stay when the system ends the app.
type liveMemory struct {
	// Hosts holds the computers that had sessions at work when the app last heard from them: the ID of their host, by server ID.
	Hosts map[string]string `json:"hosts,omitempty"`
	// Began is when the last activity was started.
	Began time.Time `json:"began,omitzero"`
}

// liveView is what one pass publishes from.
type liveView struct {
	sessions []liveSession
	// ready is false while no computer is online, none true when the app has no computer to follow.
	ready, none bool
	// unsure is set when sessions were running on a computer that has been gone too long to list them.
	unsure bool
	// waiting is set while a computer that had sessions at work in an earlier run has time left to answer in this one.
	waiting bool
	// hosts is what liveMemory.Hosts has to hold.
	hosts map[string]string
	// confirmed is the time the online computers together vouch for: the oldest of theirs.
	confirmed time.Time
	visible   bool
	enabled   bool
	approvals bool
	prefs     protocol.NotificationPreferences
	words     locales.Messages
	lang      string
	now       time.Time
}

func newLiveState(cx *core.Scope, s *AppState) *LiveState {
	l := &LiveState{
		app:       s,
		Enabled:   core.NewPersisted(cx, "kaji.liveActivity", true, core.PersistOptions{}),
		Approvals: core.NewPersisted(cx, "kaji.liveActivityApprovals", false, core.PersistOptions{}),
		Supported: runtime.GOOS == "ios" || runtime.GOOS == "android" || widget.ActivitiesEnabled(),
		android:   runtime.GOOS == "android",
		memory:    core.NewPersisted(cx, "kaji.liveActivityMemory", liveMemory{}, core.PersistOptions{}),
		tick:      core.NewSignal(cx, 0),
		answers:   core.NewSignalFunc(cx, map[string]livePhase(nil), nil),
		seen:      map[string]bool{},
		known:     map[string]bool{},
		hosts:     map[string]*liveHost{},
	}
	if !l.Supported && !widget.Available() {
		return l
	}
	l.unheard = maps.Clone(l.memory.GetUntracked().Hosts)
	cx.Effect(func() {
		if cx.Env().Lifecycle() != core.LifecycleBackground {
			// The user can answer in the app now. An answer still on its way stays, so no second one is offered beside it.
			cx.Untrack(l.clearUnconfirmed)
		}
	})
	cx.Effect(func() {
		_ = l.tick.Get()
		v := l.view()
		cx.Untrack(func() {
			l.remember(v.hosts)
			l.publishActivity(v)
			l.publishWidget(v)
			l.publishShortcuts(v)
		})
	})
	l.schedule()
	registerLive(l)
	cx.Cleanup(func() { unregisterLive(l) })
	return l
}

// schedule confirms the connections every liveRefresh and publishes again.
func (l *LiveState) schedule() {
	s := l.app
	s.Scope.AfterFunc(liveRefresh, func() {
		l.schedule()
		l.tick.Update(func(n int) int { return n + 1 })
		if cl := s.Client(); cl != nil && s.ConnStatus.GetUntracked() == "connected" {
			l.probe(s.ServerInfo.GetUntracked().ServerID, func(ctx context.Context) error {
				return cl.Call(ctx, protocol.MsgLabelListReq, nil, nil)
			}, func() bool { return s.Client() == cl })
		}
		// The active daemon's connected hosts are polled more often than this.
		for _, h := range s.RemoteSessions.GetUntracked() {
			if !h.Hub && h.Status == RemoteOnline {
				l.probe(h.ServerID, func(ctx context.Context) error {
					return s.callRemoteHost(ctx, h, protocol.MsgLabelListReq, nil, nil)
				}, func() bool { return true })
			}
		}
	})
}

// remember keeps hosts as liveMemory.Hosts.
func (l *LiveState) remember(hosts map[string]string) {
	if m := l.memory.GetUntracked(); !maps.Equal(m.Hosts, hosts) {
		m.Hosts = hosts
		_ = l.memory.Set(m)
	}
}

// probe asks a computer for a small reply, which says that its lists are current: pushes arrive in order, and after a suspension the connection may be gone without the app knowing. A reply that is no longer of use, as still says, counts for nothing.
func (l *LiveState) probe(server string, call func(ctx context.Context) error, still func() bool) {
	s := l.app
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if call(ctx) != nil {
			return
		}
		s.Scope.Post(func() {
			if h := l.hosts[server]; h != nil && h.online && still() {
				h.confirmed = liveTime(s)
				l.tick.Update(func(n int) int { return n + 1 })
			}
		})
	}()
}

// liveTime is the app's clock without its monotonic reading, which stands still while the device sleeps.
func liveTime(s *AppState) time.Time { return s.Scope.Now().Round(0) }

// view reads what the activity and the widgets follow (tracked).
func (l *LiveState) view() liveView {
	s, cx := l.app, l.app.Scope
	now := liveTime(s)
	v := liveView{
		visible: cx.Env().Lifecycle() != core.LifecycleBackground, enabled: l.Enabled.Get(), approvals: l.Approvals.Get(),
		prefs: s.NotificationPreferences(), words: locales.For(cx), lang: i18n.Language(cx), now: now,
	}
	if !l.passed.IsZero() && now.Sub(l.passed) > 2*liveRefresh {
		// The app was suspended, when it could not reconnect: the time to do so starts now.
		for _, h := range l.hosts {
			if !h.lostAt.IsZero() {
				h.lostAt = now
			}
		}
		if !l.lostAt.IsZero() {
			l.lostAt = now
		}
		if !l.readyAt.IsZero() {
			l.readyAt = now
		}
	}
	l.passed = now
	answers := l.answers.Get()
	l.syncHosts(now)
	v.none = s.ActiveHostID.Get() == "" && len(s.RemoteHosts()) == 0
	v.hosts = map[string]string{}
	visitHost := func(server string, h *liveHost) {
		if h.online {
			if !v.ready || h.confirmed.Before(v.confirmed) {
				v.confirmed = h.confirmed
			}
			v.ready = true
		}
		for _, a := range liveSessionsOf(server, h.workspaces, h.sessions, now) {
			a.Confirmed = h.confirmed
			if a.active() {
				v.hosts[server] = h.id
			}
			if len(a.Asker.PendingPermissions) > 0 && len(answers) > 0 {
				a.Answer = answers[livePermissionKey(server, a.Asker.ID, a.Asker.PendingPermissions[0].ID)]
			}
			// An answer keeps its session, however long the computer is gone: the activity has to show what became of it.
			if h.lost(now) && a.Answer == liveIdle {
				v.unsure = v.unsure || a.active()
				continue
			}
			v.sessions = append(v.sessions, a)
		}
	}
	if len(l.hosts) == 1 {
		for server, h := range l.hosts {
			visitHost(server, h)
		}
	} else if len(l.hosts) > 1 {
		for _, server := range slices.Sorted(maps.Keys(l.hosts)) {
			visitHost(server, l.hosts[server])
		}
	}
	sortLive(v.sessions)
	if len(l.unheard) > 0 {
		if v.ready && l.readyAt.IsZero() {
			l.readyAt = now
		}
		held := l.readyAt.IsZero() || now.Sub(l.readyAt) < liveHold
		maps.DeleteFunc(l.unheard, func(server, id string) bool {
			return l.hosts[server] != nil || !held && !l.follows(server, id)
		})
		v.unsure = v.unsure || len(l.unheard) > 0
		v.waiting = held && len(l.unheard) > 0
		maps.Copy(v.hosts, l.unheard)
	}
	return v
}

// follows reports whether the computer with server ID server, last reached as host id, is still saved or linked to the active daemon (tracked).
func (l *LiveState) follows(server, id string) bool {
	return slices.ContainsFunc(l.app.Hosts.Get(), func(h HostEntry) bool { return h.ID == id }) ||
		slices.ContainsFunc(l.app.RemoteHosts(), func(h RemoteHost) bool { return h.ServerID == server })
}

// lost reports whether no computer has been online for longer than reconnecting takes.
func (l *LiveState) lost(now time.Time) bool {
	return !l.lostAt.IsZero() && now.Sub(l.lostAt) >= liveHold
}

// adopt takes over the activity an earlier run of the app left, and ends any further one. An Android notification goes instead: its buttons reach only the run that posted it, so this run posts its own. Android may list it after the first pass.
func (l *LiveState) adopt() {
	if l.adopted && !l.android {
		return
	}
	l.adopted = true
	for _, a := range widget.Activities() {
		if a.Kind() != LiveActivityKind || l.known[a.ID()] {
			continue
		}
		l.known[a.ID()] = true
		if l.android || l.activity != nil {
			_ = a.End(nil, widget.DismissNow)
		} else {
			l.activity = a
		}
	}
}

// endedBySystem reports whether an activity that no longer runs was ended by the system rather than swiped away: after its hours on iOS, or as the user turned activities off in the system's settings.
func (l *LiveState) endedBySystem(now time.Time) bool {
	if !widget.ActivitiesEnabled() {
		return true
	}
	began := l.memory.GetUntracked().Began
	return !l.android && !began.IsZero() && now.Sub(began) >= liveLimit
}

// publishActivity starts, updates or ends the activity so that it shows v.
func (l *LiveState) publishActivity(v liveView) {
	if !l.Supported {
		return
	}
	l.adopt()
	if v.none || !v.enabled || !v.prefs.Enabled {
		l.dismissed = false
		l.end(nil)
		return
	}
	if v.ready {
		l.lostAt = time.Time{}
	} else {
		// While the app starts or switches computers it may know of no sessions yet, and the activity stays as it is for a while instead of leaving and coming back.
		if l.lostAt.IsZero() {
			l.lostAt = v.now
		}
		if !l.lost(v.now) && len(v.sessions) == 0 {
			return
		}
	}

	var active, shown []liveSession
	for _, a := range v.sessions {
		waits := a.Kind == AttentionPermission || a.Kind == AttentionQuestion
		if a.Muted && !(waits && v.prefs.MutedAllowUrgent) {
			continue
		}
		switch {
		case a.active():
			active = append(active, a)
			shown = append(shown, a)
			l.seen[a.key()] = true
		case l.seen[a.key()]:
			shown = append(shown, a)
		}
	}
	if len(active) == 0 {
		if v.waiting && l.activity != nil && l.shown.Title == "" {
			// It still shows what an earlier run said of a computer that has not answered yet.
			return
		}
		l.dismissed = false
		if len(shown) == 0 || l.activity == nil {
			l.end(nil)
			return
		}
		final := l.content(v, shown[0], 0)
		l.end(&final)
		return
	}
	top := active[0]
	// A failure outranks what still works, a finish does not.
	if shown[0].Kind == AttentionFailed {
		top = shown[0]
	}
	others := len(active)
	if top.active() {
		others--
	}
	if l.dismissed {
		return
	}
	key, op, allow, deny := l.activityKey(v, top, others)
	if l.activity != nil && l.hasShownKey && key == l.shownKey {
		return
	}
	c := l.contentWithApproval(v, top, others, op, allow, deny)
	if l.activity != nil {
		if sameActivity(c, l.shown) {
			l.shownKey, l.hasShownKey = key, true
			return
		}
		err := l.activity.Update(c)
		if err == nil {
			l.shown, l.shownKey, l.hasShownKey = c, key, true
		}
		if !errors.Is(err, widget.ErrActivityEnded) {
			return
		}
		l.activity, l.shown, l.hasShownKey = nil, widget.ActivityContent{}, false
		if !l.endedBySystem(v.now) {
			l.dismissed = true
			return
		}
	}
	// The system refuses to start one in the background or while the user has them off; the next change tries again.
	if a, err := widget.StartActivity(LiveActivityKind, c); err == nil {
		l.activity, l.shown, l.shownKey, l.hasShownKey = a, c, key, true
		l.known[a.ID()] = true
		m := l.memory.GetUntracked()
		m.Began = v.now
		_ = l.memory.Set(m)
	}
}

// end ends the activity, leaving final for liveFinal when there is one.
func (l *LiveState) end(final *widget.ActivityContent) {
	l.seen = map[string]bool{}
	if l.activity == nil {
		return
	}
	d := widget.DismissNow
	if final != nil {
		d = widget.DismissAt(l.app.Scope.Now().Add(liveFinal))
	}
	_ = l.activity.End(final, d)
	l.activity, l.shown, l.hasShownKey = nil, widget.ActivityContent{}, false
}

// sameActivity compares contents but for their expiry, which moves with every pass; the time they show moves with each confirmation, and brings the expiry along.
func sameActivity(a, b widget.ActivityContent) bool {
	a.Stale, b.Stale = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

// liveStateWord says a state on the activity and in the widgets.
func liveStateWord(words locales.Messages, k AttentionKind) string {
	switch k {
	case AttentionPermission:
		return words.LiveWaitingApproval()
	case AttentionQuestion:
		return words.LiveWaitingAnswer()
	case AttentionFailed:
		return words.AttentionFailed()
	case AttentionUsageLimited:
		return words.AttentionUsageLimited()
	case AttentionReady:
		return words.LiveFinished()
	}
	return words.AttentionWorking()
}

// liveColor is the color of a state, the dots' of the sidebar (theme.AttentionColor).
func liveColor(k AttentionKind) widget.Color {
	switch k {
	case AttentionPermission, AttentionQuestion:
		return widget.RGB(0xb37824).Dark(widget.RGB(0xdb932e))
	case AttentionFailed:
		return widget.RGB(0xf12e2f).Dark(widget.RGB(0xf7796d))
	case AttentionReady:
		return widget.RGB(0x299f51).Dark(widget.RGB(0x35c264))
	}
	return widget.RGB(0x268ae0).Dark(widget.RGB(0x5caaf6))
}

// liveSymbol is the SF Symbol of a state on the activity.
func liveSymbol(k AttentionKind) string {
	switch k {
	case AttentionPermission:
		return "hand.raised.fill"
	case AttentionQuestion:
		return "questionmark.bubble.fill"
	case AttentionFailed:
		return "exclamationmark.triangle.fill"
	case AttentionUsageLimited:
		return "hourglass"
	case AttentionReady:
		return "checkmark.circle.fill"
	}
	return "terminal.fill"
}

// liveClock says the time of day content was confirmed, as the app shows times elsewhere.
func liveClock(words locales.Messages, confirmed time.Time) string {
	return words.LiveAsOf(confirmed.Local().Format("15:04"))
}

func (l *LiveState) activityKey(v liveView, a liveSession, others int) (key liveActivityKey, op, allow, deny string) {
	if v.approvals && a.Answer == liveIdle && a.Kind == AttentionPermission {
		if p, text, ok := glanceable(a.Asker); ok {
			op = text
			press := livePress{Server: a.ServerID, Session: a.Asker.ID, Permission: p.ID, Asked: p.CreatedAt.UnixNano(), Operation: liveDigest(protocol.PermissionOperationText(p)), Lang: v.lang}
			deny = encodeLivePress(press)
			press.Allow = true
			allow = encodeLivePress(press)
		}
	}
	h, m, _ := a.Confirmed.Local().Clock()
	since := a.timer(v.now)
	key = liveActivityKey{
		serverID:       a.ServerID,
		id:             a.ID,
		title:          a.Title,
		kind:           a.Kind,
		answer:         a.Answer,
		others:         others,
		confirmedClock: h*60 + m,
		timerUnixNano:  since.UnixNano(),
		hasTimer:       !since.IsZero(),
		op:             op,
		allow:          allow,
		deny:           deny,
		lang:           v.lang,
		android:        l.android,
	}
	return key, op, allow, deny
}

// content is what the activity shows of a, with others more running.
func (l *LiveState) content(v liveView, a liveSession, others int) widget.ActivityContent {
	_, op, allow, deny := l.activityKey(v, a, others)
	return l.contentWithApproval(v, a, others, op, allow, deny)
}

func (l *LiveState) contentWithApproval(v liveView, a liveSession, others int, op, allow, deny string) widget.ActivityContent {
	if op != "" {
		// The command and the buttons need most of the 4 KB, and the title has one line.
		a.Title = liveColumns.Truncate(a.Title, liveCommandWidth, "…")
	}
	word := liveStateWord(v.words, a.Kind)
	switch a.Answer {
	case liveSending:
		word = v.words.LiveSending()
	case liveUnconfirmed:
		word = v.words.LiveUnconfirmed()
	}
	line := word
	if others > 0 {
		line += " · " + v.words.LiveMore(strconv.Itoa(others))
	}
	asOf := liveClock(v.words, a.Confirmed)
	c := widget.ActivityContent{
		Title: a.Title, Body: line + " · " + asOf, Status: word, Symbol: liveSymbol(a.Kind), Tint: liveColor(a.Kind),
		URL: BuildSessionDeepLink(a.ServerID, a.ID), Stale: a.Confirmed.Add(liveStale),
	}
	since := a.timer(v.now)
	c.Timer = since
	if l.android {
		if op != "" {
			// A notification has one line for its text: the operation, as it is what Allow once allows.
			c.Body = op
			// Android shows no expiry, and keeps the notification when it ends the app, whose buttons then do nothing: the title says both, before the system cuts it.
			rest := " · " + a.Confirmed.Local().Format("15:04") + " · " + v.words.LiveWhileRunning()
			c.Title = liveColumns.Truncate(a.Title, max(liveCommandWidth-liveColumns.StringWidth(rest), 0), "…") + rest
			c.Actions = []widget.ActivityAction{{ID: deny, Title: v.words.PermissionDeny()}, {ID: allow, Title: v.words.PermissionAllowOnce()}}
		}
		return c
	}
	// text is a line in a system text style, or, beside the buttons, in a fixed size: iOS cuts an activity off at 160 points, which must not take the command or a button however large the user's text is.
	text := func(style widget.TextStyle, size core.Points, st widget.Style) widget.Style {
		if op == "" {
			st.TextStyle = style
		} else {
			st.FontSize = size
		}
		return st
	}
	gap, lines := core.Points(10), 2
	var ask []widget.View
	if op != "" {
		gap, lines = 8, 1
		ask = []widget.View{
			widget.Text{Content: op, Style: widget.Style{FontSize: 12, MinScale: 0.75, MaxLines: 1, FontDesign: widget.Monospaced, FillWidth: true, AlignItems: widget.AlignStart, Padding: core.Edges{Top: 5, Bottom: 5, Left: 10, Right: 10}, Background: liveFill, CornerRadius: 8}},
			widget.Row{Style: widget.Style{Gap: 8, FillWidth: true}, Children: []widget.View{
				liveButton(v.words.PermissionDeny(), deny, liveFill, widget.Primary),
				liveButton(v.words.PermissionAllowOnce(), allow, widget.RGB(0x268ae0), widget.RGB(0xffffff)),
			}},
		}
		// One text rather than a column, as the content has to stay within 4 KB.
		c.Center = widget.Text{Content: a.Title + "\n" + line + "\n" + asOf, Style: widget.Style{FontSize: 13, MaxLines: 4, FillWidth: true, AlignItems: widget.AlignStart}}
		c.Bottom = widget.Column{Style: widget.Style{Gap: 8, FillWidth: true}, Children: ask}
	}
	right := []widget.View{widget.Text{Content: asOf, Style: text(widget.Caption2, 11, widget.Style{Color: widget.Secondary, MaxLines: 1})}}
	if !since.IsZero() {
		right = append([]widget.View{widget.Date{Time: since, Format: widget.Timer, Style: text(widget.Title3, 18, widget.Style{FontWeight: core.FontWeightSemibold, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, AlignItems: widget.AlignEnd, MaxLines: 1, Width: 88})}}, right...)
	}
	c.LockScreen = widget.Column{Style: widget.Style{Gap: gap, AlignItems: widget.AlignStart, FillWidth: true, Padding: core.Edges{Top: 14, Bottom: 14, Left: 16, Right: 16}}, Children: append([]widget.View{
		widget.Row{Style: widget.Style{Gap: 10, FillWidth: true}, Children: []widget.View{
			widget.Symbol{Name: c.Symbol, Style: text(widget.Title2, 22, widget.Style{Color: c.Tint})},
			widget.Column{Style: widget.Style{Gap: 2, AlignItems: widget.AlignStart, FillWidth: true}, Children: []widget.View{
				widget.Text{Content: a.Title, Style: text(widget.Headline, 16, widget.Style{FontWeight: core.FontWeightSemibold, MaxLines: 1})},
				widget.Text{Content: line, Style: text(widget.Subheadline, 13, widget.Style{Color: widget.Secondary, MaxLines: lines, MinScale: 0.75})},
			}},
			widget.Column{Style: widget.Style{Gap: 2, AlignItems: widget.AlignEnd}, Children: right},
		}},
	}, ask...)}
	if _, err := widget.ActivityState(c); op != "" && errors.Is(err, widget.ErrActivityTooLarge) {
		// The command counts twice, and more in characters JSON escapes: better the state alone than no activity.
		v.approvals = false
		return l.content(v, a, others)
	}
	return c
}

// liveFill is the quiet fill of the command and of Deny.
var liveFill = widget.RGBA(0x808080, 0.22)

func liveButton(title, action string, fill, text widget.Color) widget.View {
	return widget.Button{Action: action, Style: widget.Style{FillWidth: true}, Children: []widget.View{
		widget.Text{Content: title, Style: widget.Style{FontSize: 14, MinScale: 0.75, FontWeight: core.FontWeightSemibold, Color: text, MaxLines: 1, FillWidth: true, Padding: core.Edges{Top: 9, Bottom: 9}, Background: fill, CornerRadius: 10}},
	}}
}

// liveCommandWidth is how many columns of a command, its tool included, the activity can show whole, on the one line it has on the Lock Screen of a phone and in an Android notification.
const liveCommandWidth = 40

// liveColumns counts columns as a terminal does, taking characters of ambiguous width as wide.
var liveColumns = &runewidth.Condition{EastAsianWidth: true}

// glanceable is protocol.GlanceablePermission within what the activity can show whole, the tool and its operation: plain characters that fit its one line. Only a shell's command says all there is to a request: a path leaves out what is done to the file, and another tool's command argument means what that tool makes of it.
func glanceable(a protocol.SessionSnapshot) (protocol.SessionPermissionRequest, string, bool) {
	p, op, ok := protocol.GlanceablePermission(a)
	if !ok || strings.TrimSpace(p.Command) == "" || p.ToolName != "Bash" && p.ToolName != "CodexBash" {
		return p, "", false
	}
	op = p.ToolName + " - " + op
	hidden := strings.ContainsFunc(op, func(r rune) bool { return !unicode.IsPrint(r) })
	return p, op, !hidden && liveColumns.StringWidth(op) <= liveCommandWidth
}
