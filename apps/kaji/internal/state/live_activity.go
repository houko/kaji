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
	LiveActivityKind = "agents"
	// liveRefresh is how often a running app confirms the activity is still true, and so moves the time it shows.
	liveRefresh = time.Minute
	// liveStale is how long content counts as current without a refresh. Nothing updates the activity or a widget once the system suspends the app.
	liveStale = 15 * time.Minute
	// liveHold is how long a lost connection leaves the activity as it is, for the app to reconnect.
	liveHold = 2 * time.Minute
	// liveFinal is how long the last state stays on the Lock Screen once nothing runs.
	liveFinal = 5 * time.Minute
)

// LiveState mirrors the agents that run on the connected computers to the system: one Live Activity (an ongoing notification on Android) for the most urgent, and the Home Screen widgets. The UI goroutine owns it.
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

	clock   *TurnClock
	tick    *core.Signal[int]
	answers *core.Signal[map[string]livePhase]
	// hosts holds the computers by server ID.
	hosts map[string]*liveHost
	// lostAt is since when no computer is online, zero while one is.
	lostAt time.Time
	// passed is when the last pass ran.
	passed time.Time

	adopted  bool
	activity *widget.Activity
	shown    widget.ActivityContent
	// dismissed is set once the user swiped the activity away: it stays away until nothing runs.
	dismissed bool
	// seen holds the conversations the activity followed, whose end it may tell.
	seen map[string]bool

	widgetShown []widget.Entry
	widgetAt    time.Time
}

// liveView is what one pass publishes from.
type liveView struct {
	agents []liveAgent
	// ready is false while no computer is online, none true when the app has no computer to follow.
	ready, none bool
	// unsure is set when agents were running on a computer that has been gone too long to list them.
	unsure bool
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
		clock:     NewTurnClock(),
		tick:      core.NewSignal(cx, 0),
		answers:   core.NewSignalFunc(cx, map[string]livePhase(nil), nil),
		seen:      map[string]bool{},
		hosts:     map[string]*liveHost{},
	}
	if !l.Supported && !widget.Available() {
		return l
	}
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
			l.publishActivity(v)
			l.publishWidget(v)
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
		for _, h := range s.RemoteAgents.GetUntracked() {
			if !h.Hub && h.Status == RemoteOnline {
				l.probe(h.ServerID, func(ctx context.Context) error {
					return s.callRemoteHost(ctx, h, protocol.MsgLabelListReq, nil, nil)
				}, func() bool { return true })
			}
		}
	})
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
	}
	l.passed = now
	answers := l.answers.Get()
	l.syncHosts(now)
	v.none = s.ActiveHostID.Get() == "" && len(s.RemoteHosts()) == 0
	for _, server := range slices.Sorted(maps.Keys(l.hosts)) {
		h := l.hosts[server]
		if h.online {
			if !v.ready || h.confirmed.Before(v.confirmed) {
				v.confirmed = h.confirmed
			}
			v.ready = true
		}
		for _, a := range liveAgentsOf(server, h.workspaces, h.agents, now, l.clock) {
			a.Confirmed = h.confirmed
			if len(a.Asker.PendingPermissions) > 0 {
				a.Answer = answers[livePermissionKey(server, a.Asker.ID, a.Asker.PendingPermissions[0].ID)]
			}
			// An answer keeps its agent, however long the computer is gone: the activity has to show what became of it.
			if h.lost(now) && a.Answer == liveIdle {
				v.unsure = v.unsure || a.active()
				continue
			}
			v.agents = append(v.agents, a)
		}
	}
	sortLive(v.agents)
	return v
}

// lost reports whether no computer has been online for longer than reconnecting takes.
func (l *LiveState) lost(now time.Time) bool {
	return !l.lostAt.IsZero() && now.Sub(l.lostAt) >= liveHold
}

// publishActivity starts, updates or ends the activity so that it shows v.
func (l *LiveState) publishActivity(v liveView) {
	if !l.Supported {
		return
	}
	if !l.adopted {
		// An earlier run's activity goes on in this one.
		l.adopted = true
		for _, a := range widget.Activities() {
			if a.Kind() != LiveActivityKind {
				continue
			}
			if l.activity == nil {
				l.activity = a
			} else {
				_ = a.End(nil, widget.DismissNow)
			}
		}
	}
	if v.none || !v.enabled || !v.prefs.Enabled {
		l.end(nil)
		return
	}
	if v.ready {
		l.lostAt = time.Time{}
	} else {
		// While the app starts or switches computers it may know of no agents yet, and the activity stays as it is for a while instead of leaving and coming back.
		if l.lostAt.IsZero() {
			l.lostAt = v.now
		}
		if !l.lost(v.now) && len(v.agents) == 0 {
			return
		}
	}

	var active, shown []liveAgent
	for _, a := range v.agents {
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
	c := l.content(v, top, others)
	if l.activity != nil {
		if sameActivity(c, l.shown) {
			return
		}
		switch err := l.activity.Update(c); {
		case err == nil:
			l.shown = c
		case errors.Is(err, widget.ErrActivityEnded):
			l.activity, l.dismissed = nil, true
		}
		return
	}
	// The system refuses to start one in the background or while the user has them off; the next change tries again.
	if a, err := widget.StartActivity(LiveActivityKind, c); err == nil {
		l.activity, l.shown = a, c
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
	l.activity, l.shown = nil, widget.ActivityContent{}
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

// content is what the activity shows of a, with others more running.
func (l *LiveState) content(v liveView, a liveAgent, others int) widget.ActivityContent {
	op, allow, deny := "", "", ""
	if v.approvals && a.Answer == liveIdle && a.Kind == AttentionPermission {
		if p, text, ok := glanceable(a.Asker); ok {
			op = text
			press := livePress{Server: a.ServerID, Agent: a.Asker.ID, Permission: p.ID, Asked: p.CreatedAt.UnixNano(), Operation: liveDigest(op), Lang: v.lang}
			deny = encodeLivePress(press)
			press.Allow = true
			allow = encodeLivePress(press)
			// The command and the buttons need most of the 4 KB, and the title has one line.
			a.Title = liveColumns.Truncate(a.Title, liveCommandWidth, "…")
		}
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
		URL: BuildAgentDeepLink(a.ServerID, a.ID), Stale: a.Confirmed.Add(liveStale),
	}
	since := a.timer(v.now)
	c.Timer = since
	if l.android {
		if op != "" {
			// A notification has one line for its text: the operation, as it is what Allow once allows.
			c.Body = op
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

// liveCommandWidth is how many columns of a command the activity can show whole, on the one line it has on the Lock Screen of a phone and in an Android notification.
const liveCommandWidth = 40

// liveColumns counts columns as a terminal does, taking characters of ambiguous width as wide.
var liveColumns = &runewidth.Condition{EastAsianWidth: true}

// glanceable is protocol.GlanceablePermission within what the activity can show whole: plain characters that fit its one line.
func glanceable(a protocol.AgentSnapshot) (protocol.AgentPermissionRequest, string, bool) {
	p, op, ok := protocol.GlanceablePermission(a)
	hidden := strings.ContainsFunc(op, func(r rune) bool { return !unicode.IsPrint(r) })
	return p, op, ok && !hidden && liveColumns.StringWidth(op) <= liveCommandWidth
}
