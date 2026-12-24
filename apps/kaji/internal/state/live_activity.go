package state

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	// confirmed is when a computer last told what the lists hold, the time the activity and the widgets show.
	confirmed time.Time
	lostAt    time.Time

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
	// ready is false while the active computer's lists are not those of a live connection, none true when the app has no computer to follow.
	ready, none bool
	// answering is set while an answer given on the activity is on its way or unconfirmed.
	answering bool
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
	}
	if !l.Supported && !widget.Available() {
		return l
	}
	// The lists change only with what a computer sends, so each change confirms them.
	cx.Effect(func() {
		_, _ = s.Agents.Get(), s.RemoteAgents.Get()
		cx.Untrack(func() { l.confirmed = s.Scope.Now() })
	})
	cx.Effect(func() {
		if cx.Env().Lifecycle() != core.LifecycleBackground {
			// The user can answer in the app now, and sees there what became of an answer.
			cx.Untrack(func() { l.answers.Set(nil) })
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

// schedule confirms the connection every liveRefresh and publishes again.
func (l *LiveState) schedule() {
	s := l.app
	s.Scope.AfterFunc(liveRefresh, func() {
		l.schedule()
		l.tick.Update(func(n int) int { return n + 1 })
		cl := s.Client()
		if cl == nil || s.ConnStatus.GetUntracked() != "connected" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// After a suspension the connection may be gone without the app knowing, so a reply, not the status, moves the time shown. Pushes arrive in order, so with it the lists are current.
			if _, err := cl.ListLabels(ctx); err == nil {
				s.Scope.Post(func() {
					if s.Client() == cl {
						l.confirmed = s.Scope.Now()
						l.tick.Update(func(n int) int { return n + 1 })
					}
				})
			}
		}()
	})
}

// view reads what the activity and the widgets follow (tracked).
func (l *LiveState) view() liveView {
	s, cx := l.app, l.app.Scope
	now := s.Scope.Now()
	v := liveView{
		visible: cx.Env().Lifecycle() != core.LifecycleBackground, enabled: l.Enabled.Get(), approvals: l.Approvals.Get(),
		prefs: s.NotificationPreferences(), words: locales.For(cx), lang: i18n.Language(cx), now: now,
	}
	answers := l.answers.Get()
	local, workspaces, agents := s.ConnStatus.Get() == "connected", s.Workspaces.Get(), s.Agents.Get()
	server, host, remotes := s.ServerInfo.Get().ServerID, s.ActiveHostID.Get(), s.RemoteHosts()
	v.ready = local && s.Home.directoryReady && server != "" || host == "" && len(remotes) > 0
	v.none = host == "" && len(remotes) == 0
	// While the app reconnects the lists are the last ones it had, which an answer being sent still shows with.
	if host != "" && server != "" && s.Home.directoryReady && (v.ready || !l.lost(now)) {
		v.agents = liveAgentsOf(server, workspaces, agents, now, l.clock)
	}
	for _, h := range remotes {
		if h.Status == RemoteOnline && h.ServerID != "" {
			v.agents = append(v.agents, liveAgentsOf(h.ServerID, h.Workspaces, h.Agents, now, l.clock)...)
		}
	}
	for i := range v.agents {
		if a := &v.agents[i]; len(a.Asker.PendingPermissions) > 0 {
			a.Answer = answers[livePermissionKey(a.ServerID, a.Asker.ID, a.Asker.PendingPermissions[0].ID)]
			v.answering = v.answering || a.Answer != liveIdle
		}
	}
	sortLive(v.agents)
	return v
}

// lost reports whether the connection has been gone for longer than reconnecting takes.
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
		// The activity says since when it holds, so it stays as it is for a while instead of leaving and coming back.
		if l.lostAt.IsZero() {
			l.lostAt = v.now
		}
		if !l.lost(v.now) && !v.answering {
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

// liveClock is the time of day the content was confirmed, as the app shows times elsewhere.
func (l *LiveState) liveClock(v liveView) string {
	return v.words.LiveAsOf(l.confirmed.Local().Format("15:04"))
}

// content is what the activity shows of a, with others more running.
func (l *LiveState) content(v liveView, a liveAgent, others int) widget.ActivityContent {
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
	asOf := l.liveClock(v)
	c := widget.ActivityContent{
		Title: a.Title, Body: line + " · " + asOf, Status: word, Symbol: liveSymbol(a.Kind), Tint: liveColor(a.Kind),
		URL: BuildAgentDeepLink(a.ServerID, a.ID), Stale: v.now.Add(liveStale),
	}
	if a.active() {
		c.Timer = a.Since
	}
	op, allow, deny := "", "", ""
	if v.approvals && a.Answer == liveIdle && a.Kind == AttentionPermission {
		if p, text, ok := l.glanceable(a.Asker); ok {
			op = text
			allow = encodeLivePress(livePress{Allow: true, Server: a.ServerID, Agent: a.Asker.ID, Permission: p.ID, Asked: p.CreatedAt.UnixNano(), Operation: liveDigest(op), Lang: v.lang})
			deny = encodeLivePress(livePress{Server: a.ServerID, Agent: a.Asker.ID, Permission: p.ID, Asked: p.CreatedAt.UnixNano(), Operation: liveDigest(op), Lang: v.lang})
		}
	}
	if l.android {
		if op != "" {
			// A notification has one line for its text: the operation, as it is what Allow once allows.
			c.Body = op
			c.Actions = []widget.ActivityAction{{ID: deny, Title: v.words.PermissionDeny()}, {ID: allow, Title: v.words.PermissionAllowOnce()}}
		}
		return c
	}
	var ask []widget.View
	if op != "" {
		ask = []widget.View{
			widget.Text{Content: op, Style: widget.Style{TextStyle: widget.Footnote, FontDesign: widget.Monospaced, FillWidth: true, AlignItems: widget.AlignStart, Padding: core.Edges{Top: 6, Bottom: 6, Left: 10, Right: 10}, Background: liveFill, CornerRadius: 8}},
			widget.Row{Style: widget.Style{Gap: 8, FillWidth: true}, Children: []widget.View{
				liveButton(v.words.PermissionDeny(), deny, liveFill, widget.Primary),
				liveButton(v.words.PermissionAllowOnce(), allow, widget.RGB(0x268ae0), widget.RGB(0xffffff)),
			}},
		}
		c.Bottom = widget.Column{Style: widget.Style{Gap: 8, FillWidth: true}, Children: ask}
	}
	right := []widget.View{widget.Text{Content: asOf, Style: widget.Style{TextStyle: widget.Caption2, Color: widget.Secondary, MaxLines: 1}}}
	if a.active() {
		right = append([]widget.View{widget.Date{Time: a.Since, Format: widget.Timer, Style: widget.Style{TextStyle: widget.Title3, FontWeight: core.FontWeightSemibold, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, AlignItems: widget.AlignEnd, MaxLines: 1, Width: 88}}}, right...)
	}
	c.LockScreen = widget.Column{Style: widget.Style{Gap: 10, AlignItems: widget.AlignStart, FillWidth: true, Padding: core.Edges{Top: 14, Bottom: 14, Left: 16, Right: 16}}, Children: append([]widget.View{
		widget.Row{Style: widget.Style{Gap: 10, FillWidth: true}, Children: []widget.View{
			widget.Symbol{Name: c.Symbol, Style: widget.Style{TextStyle: widget.Title2, Color: c.Tint}},
			widget.Column{Style: widget.Style{Gap: 2, AlignItems: widget.AlignStart, FillWidth: true}, Children: []widget.View{
				widget.Text{Content: a.Title, Style: widget.Style{TextStyle: widget.Headline, MaxLines: 1}},
				widget.Text{Content: line, Style: widget.Style{TextStyle: widget.Subheadline, Color: widget.Secondary, MaxLines: 2}},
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
		widget.Text{Content: title, Style: widget.Style{TextStyle: widget.Subheadline, FontWeight: core.FontWeightSemibold, Color: text, MaxLines: 1, FillWidth: true, Padding: core.Edges{Top: 9, Bottom: 9}, Background: fill, CornerRadius: 10}},
	}}
}

// glanceable is protocol.GlanceablePermission within what the activity can show whole: one line of plain characters, short enough for the few lines of the Lock Screen, or the single one of an Android notification.
func (l *LiveState) glanceable(a protocol.AgentSnapshot) (protocol.AgentPermissionRequest, string, bool) {
	p, op, ok := protocol.GlanceablePermission(a)
	limit := 120
	if l.android {
		limit = 40
	}
	hidden := strings.ContainsFunc(op, func(r rune) bool { return !unicode.IsPrint(r) })
	return p, op, ok && !hidden && utf8.RuneCountInString(op) <= limit
}
