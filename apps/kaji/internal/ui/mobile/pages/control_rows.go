package pages

import (
	"cmp"
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlFollowed is how many rows from the top say what their session does right now, which takes a subscription to each.
const controlFollowed = 12

// controlRowState is a mounted row of the list.
type controlRowState struct {
	*controlPage
	cx  *core.Scope
	row func() state.ControlRow
}

// live reports whether the row's host answers, so that what it says is so now.
func (r controlRowState) live() bool { return r.answers(r.row()) }

// answers reports whether row's host is there.
func (c *controlPage) answers(row state.ControlRow) bool {
	if row.HostID != "" {
		return !row.Offline
	}
	return phone.Online(c.app)
}

// runs reports whether the row's work can be stopped from here.
func (r controlRowState) runs() bool {
	return r.row().Kind == state.AttentionWorking && r.live() && (r.row().Session.ID != "" || r.row().Owner == state.ControlMission)
}

func (r controlRowState) openMission() bool {
	row := r.row()
	return row.Owner == state.ControlMission && row.Mission.Status != protocol.BotItemClosed
}

func (r controlRowState) completes() bool {
	ws := r.row().Workspace.ID
	return ws != "" && !r.openMission() && phone.Online(r.app) && r.app.Shell.CanComplete(ws)
}

// thread is one conversation of the list.
func (c *controlPage) thread(cx *core.Scope, item func() state.ControlRow, _ func() int) core.Node {
	built := core.Untracked(cx, item)
	key, app := built.Key, c.app
	r := controlRowState{controlPage: c, cx: cx, row: item}
	// Everything that builds a part of the row is a memo: news of the row must not take it from under the finger.
	memo := func(f func() bool) func() bool { return core.NewMemo(cx, f).Get }
	runs, completes := memo(r.runs), memo(r.completes)
	here := memo(func() bool { return phone.Online(app) && item().Workspace.ID != "" })
	action := core.NewMemo(cx, r.action).Get
	name := func() string { return phone.RowName(item()) }
	row := phone.ThreadRow{
		TestID: "control-row-" + key,
		LabelFunc: func() string {
			parts := []string{name(), cmp.Or(phone.RowWork(item()), phone.RowPlace(app, item()))}
			if k := item().Kind; k != state.AttentionIdle && (k != state.AttentionWorking || r.live()) {
				parts = append(parts, theme.AttentionLabel(cx, k))
			}
			parts = append(parts, r.preview())
			return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), ", ")
		},
		Avatar: phone.RowAvatar(cx, app, func() state.ControlRow {
			row := item()
			if row.Kind == state.AttentionWorking && !r.live() {
				row.Kind = state.AttentionIdle
			}
			return row
		}, phone.AvatarRow, nil),
		Name:    name,
		Time:    func() string { return controlWhen(cx, item().At, c.clock.Get()) },
		Tone:    r.tone,
		Preview: r.preview,
		Lines: func() int {
			switch {
			case len(c.view().Chips) > 0:
				return 1
			case r.tone() == phone.ToneUnread:
				return 3
			}
			return 2
		},
		Action: &phone.RowAction{TestID: "control-act-" + key, Shown: func() bool { return action() != controlNoAction }, Text: func() string {
			if action() == controlRetry {
				return locales.SessionMoveRetry(cx)
			}
			return locales.BotsResume(cx)
		}, OnPress: c.steady(key, r.act)},
		Shown:   memo(func() bool { return app.Shell.PhoneShows(state.PhoneThread, item().Workspace.ID) }),
		OnPress: c.steady(key, func() { app.Control.Open(core.Untracked(cx, item)) }),
	}
	if phone.RowWork(built) != "" {
		row.Work = func() string { return phone.RowWork(item()) }
	} else {
		row.Project = func() string { return phone.RowPlace(app, item()) }
	}
	if built.HostID != "" {
		return row
	}
	later := func() { c.later.Set(core.Untracked(cx, item).Workspace.ID) }
	row.Group = c.swipes
	row.Swipe = func() []phone.SwipeAction {
		var acts []phone.SwipeAction
		switch {
		case runs():
			acts = append(acts, phone.SwipeAction{TestID: "control-stop-" + key, Text: func() string { return locales.SessionStop(cx) }, Icon: lucide.Square, Stops: true, OnPress: c.steady(key, r.stop)})
		case completes():
			acts = append(acts, phone.SwipeAction{TestID: "control-done-" + key, Text: func() string { return locales.PhControlDone(cx) }, Icon: lucide.Check, OnPress: c.steady(key, r.complete)})
		}
		if here() {
			acts = append(acts, phone.SwipeAction{TestID: "control-snooze-" + key, Text: func() string { return locales.PhControlLater(cx) }, Icon: lucide.AlarmClock, OnPress: c.steady(key, later)})
		}
		return acts
	}
	row.Menu = r.menu(key, runs, completes, here)
	return row
}

// menu is what holding the row offers.
func (r controlRowState) menu(key string, runs, completes, here func() bool) []core.Node {
	app, row := r.app, r.row
	when := func(shown func() bool, icon phone.Icon, id string, text func(*core.Scope) string, press func()) core.Node {
		return core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{TestID: "control-menu-" + id + "-" + key, Icon: icon, TextFunc: func() string { return text(cx) }, OnSelect: press}
		}}
	}
	ws := func() string { return core.Untracked(r.cx, row).Workspace.ID }
	return []core.Node{
		motion.MenuItem{TestID: "control-menu-open-" + key, Icon: lucide.MessageCircle, TextFunc: func() string { return locales.ShellOpen(r.cx) }, OnSelect: func() { app.Control.Open(core.Untracked(r.cx, row)) }},
		when(func() bool {
			k := row().Kind
			return here() && (k == state.AttentionReady || k == state.AttentionFailed && !r.openMission())
		}, lucide.CheckCheck, "read", locales.WorkspaceMarkRead, func() { app.MarkWorkspaceRead(ws()) }),
		when(here, lucide.Pin, "pin", func(cx *core.Scope) string {
			if row().Workspace.Pinned {
				return locales.ActionUnpin(cx)
			}
			return locales.PhControlPin(cx)
		}, func() { app.Shell.TogglePin(ws()) }),
		core.Show{When: here, Then: func(cx *core.Scope) core.Node {
			return motion.Submenu{TestID: "control-menu-later-" + key, Icon: lucide.AlarmClock, TextFunc: func() string { return locales.PhControlLater(cx) }, Back: locales.ShellBack(cx), Children: []core.Node{
				shellkit.SnoozeItems(cx, app, func() protocol.Workspace { return row().Workspace }, nil, nil),
			}}
		}},
		when(runs, lucide.Square, "stop", locales.SessionStop, r.stop),
		when(completes, lucide.Check, "done", locales.PhControlDone, r.complete),
	}
}

func (r controlRowState) stop() {
	row := core.Untracked(r.cx, r.row)
	r.cx.PlayHaptic(core.HapticLight)
	if row.Owner == state.ControlMission && row.Mission.Status != protocol.BotItemClosed {
		if studio := r.app.Shell.Studio.GetUntracked(); studio != nil {
			studio.Control(row.Mission, "stop", "")
		}
		return
	}
	r.app.Bots.StopSession(row.Session.ID)
}

func (r controlRowState) complete() {
	r.app.Shell.DoneWorkspaces([]string{core.Untracked(r.cx, r.row).Workspace.ID})
}

// controlAct is the one thing to do about failed work from its row.
type controlAct uint8

const (
	controlNoAction controlAct = iota
	// controlResume goes on with a mission that stopped, controlRenew with a turn the account's limit stopped, and controlRetry sends a session its last message again.
	controlResume
	controlRenew
	controlRetry
)

func (r controlRowState) action() controlAct {
	row := r.row()
	if row.HostID != "" || !phone.Online(r.app) || row.Kind != state.AttentionFailed && row.Kind != state.AttentionUsageLimited {
		return controlNoAction
	}
	switch {
	case r.openMission():
		// One that used up its budget asks for more on its own page.
		if row.Mission.Studio.BudgetReached() {
			return controlNoAction
		}
		return controlResume
	case row.Session.UsageLimit != nil:
		return controlRenew
	case state.SessionAttention(row.Session) != state.AttentionFailed || r.retrying.Get()[row.Session.ID]:
		// A sub-agent of it failed, which its own last message does not start again, or the message is already on its way.
		return controlNoAction
	case r.lastPrompt() != "" && r.app.Shell.Studio.Get() != nil:
		return controlRetry
	}
	return controlNoAction
}

func (r controlRowState) act() {
	app, row := r.app, core.Untracked(r.cx, r.row)
	studio := app.Shell.Studio.GetUntracked()
	r.cx.PlayHaptic(core.HapticLight)
	switch core.Untracked(r.cx, r.action) {
	case controlResume:
		if studio != nil {
			studio.Control(row.Mission, "resume", "")
		}
	case controlRenew:
		app.SetSessionUsageLimit(row.Session.ID, row.Session.UsageLimit.RunID, nil, true)
	case controlRetry:
		id, prompt := row.Session.ID, core.Untracked(r.cx, r.lastPrompt)
		r.retry(id, true)
		studio.CommandSession(id, prompt, false, func(bool) { r.retry(id, false) })
	}
}

func (c *controlPage) retry(session string, on bool) {
	next := maps.Clone(c.retrying.GetUntracked())
	if on {
		next[session] = true
	} else {
		delete(next, session)
	}
	c.retrying.Set(next)
}

// lastPrompt is the user's last message to the row's session in full, "" while it is not known or had files, which go with a message from the conversation only.
func (r controlRowState) lastPrompt() string {
	rows := r.app.TimelineSignal(r.row().Session.ID).Get()
	for i := len(rows) - 1; i >= 0; i-- {
		if it := rows[i].Item; it.Type == protocol.TimelineUserMessage && !rows[i].Retired {
			if len(it.Attachments) > 0 {
				return ""
			}
			return strings.TrimSpace(it.Text)
		}
	}
	return ""
}

// unsent is the oldest message of the user's to row that has not left the phone.
func (c *controlPage) unsent(row state.ControlRow) string {
	for _, e := range c.app.Outbox.EntriesOf(cmp.Or(row.HostID, c.app.ActiveHostID.Get())) {
		ws := e.WorkspaceID
		if e.SessionID != "" {
			sessions := c.app.HostSessions(row.HostID)
			if i := slices.IndexFunc(sessions, func(a protocol.SessionSnapshot) bool { return a.ID == e.SessionID }); i >= 0 {
				ws = sessions[i].WorkspaceID
			}
		}
		if e.SessionID != "" && e.SessionID == row.Session.ID || ws != "" && ws == row.Workspace.ID {
			return e.Summary()
		}
	}
	return ""
}

func (r controlRowState) tone() phone.Tone {
	switch row := r.row(); {
	case row.Waits():
		return phone.ToneWaiting
	case r.unsent(r.row()) != "":
		return phone.ToneQueued
	case row.Kind == state.AttentionFailed || row.Kind == state.AttentionUsageLimited:
		return phone.ToneFailed
	case row.Kind == state.AttentionWorking && r.live():
		return phone.ToneRunning
	case row.Kind == state.AttentionReady:
		return phone.ToneUnread
	}
	return phone.ToneRead
}

// preview is what the row says: what it asks, why it failed, what it does or what came of it.
func (r controlRowState) preview() string {
	cx, row := r.cx, r.row()
	said := cmp.Or(row.Session.LastAssistantText, row.Session.LastUserText)
	switch r.tone() {
	case phone.ToneWaiting:
		if len(row.Requests) == 0 {
			return cmp.Or(screens.ControlWaitText(cx, row.Mission.WaitReason), theme.AttentionLabel(cx, row.Kind))
		}
		req := row.Requests[0]
		if q := req.Card.Question.Questions; req.Kind == state.ControlQuestion && len(q) == 1 && q[0].Question != "" {
			return protocol.PlainMarkdown(q[0].Question)
		}
		return phone.RequestKind(cx, req)
	case phone.ToneQueued:
		return locales.PhControlToSend(cx, protocol.PreviewText(r.unsent(r.row())))
	case phone.ToneFailed:
		if r.openMission() {
			return protocol.PreviewText(cmp.Or(screens.ControlWaitText(cx, row.Mission.WaitReason), state.ErrorText(cx, row.Session.LastError), companydata.StudioPhase(cx, row.Mission)))
		}
		return protocol.PreviewText(cmp.Or(state.ErrorText(cx, row.Session.LastError), theme.AttentionLabel(cx, row.Kind)))
	}
	if row.Kind == state.AttentionWorking {
		if waits := theme.WaitingLabel(cx, row.Session); waits != "" && r.live() {
			return waits
		}
		if row.HostID == "" {
			if text := controlDoing(cx, r.app.TimelineSignal(row.Session.ID).Get(), r.live()); text != "" {
				return text
			}
		}
		if !r.live() {
			return locales.PhControlWasWorking(cx)
		}
		if r.openMission() {
			return companydata.StudioPhase(cx, row.Mission)
		}
		return cmp.Or(theme.ActivityLabel(cx, protocol.SessionActivity(row.Session)), locales.PhControlWorking(cx))
	}
	if said == "" && row.Owner == state.ControlMission {
		return companydata.StudioPhase(cx, row.Mission)
	}
	said = protocol.PlainMarkdown(said)
	if row.Owner == state.ControlMission && strings.HasPrefix(said, "{") {
		return controlDecided(cx, row.Mission)
	}
	if len(r.view().Chips) > 0 {
		return controlFirstSentence(said)
	}
	return said
}

// controlDecided says what a mission's lead decided, whose own words are JSON for the host to read.
func controlDecided(cx *core.Scope, m protocol.BotItem) string {
	if m.Studio == nil || m.Studio.Strategy == nil || m.Studio.NextCycle != "" {
		return companydata.StudioPhase(cx, m)
	}
	next := m.Studio.Strategy
	text := protocol.PlainMarkdown(cmp.Or(next.Brief, next.Reason))
	if text == "" {
		return screens.StrategyAction(cx, next.Action)
	}
	return screens.StrategyAction(cx, next.Action) + " · " + text
}

// controlDoing says what the session of rows does, the tool it called last, and what it did last once its host is gone. It is empty while the session thinks or writes.
func controlDoing(cx *core.Scope, rows []protocol.TimelineRow, now bool) string {
	i := len(rows) - 1
	for i >= 0 && (rows[i].Retired || rows[i].Item.Type == protocol.TimelineTodo || rows[i].Item.Type == protocol.TimelineNotification || rows[i].Item.Type == protocol.TimelineAutoReview) {
		i--
	}
	if i < 0 || rows[i].Item.Type != protocol.TimelineToolCall || rows[i].Item.Detail == nil {
		return ""
	}
	say := func(is, was func(*core.Scope, string) string, of string) string {
		of = protocol.PreviewText(of)
		if of == "" {
			return ""
		}
		if now {
			return is(cx, of)
		}
		return was(cx, of)
	}
	// Paths come from the host, which may be Windows.
	base := func(p string) string {
		if p == "" {
			return ""
		}
		return path.Base(strings.ReplaceAll(p, `\`, "/"))
	}
	switch d := rows[i].Item.Detail; d.Type {
	case protocol.ToolDetailShell:
		return say(locales.PhControlRunningCommand, locales.PhControlWasRunning, d.Command)
	case protocol.ToolDetailEdit, protocol.ToolDetailWrite:
		return say(locales.PhControlEditing, locales.PhControlWasEditing, base(d.FilePath))
	case protocol.ToolDetailRead:
		return say(locales.PhControlReading, locales.PhControlWasReading, base(d.FilePath))
	case protocol.ToolDetailSearch:
		return say(locales.PhControlSearching, locales.PhControlWasSearching, d.Query)
	case protocol.ToolDetailFetch:
		site := d.URL
		if u, err := url.Parse(d.URL); err == nil && u.Host != "" {
			site = u.Host
		}
		return say(locales.PhControlReading, locales.PhControlWasReading, site)
	}
	return ""
}

// controlFirstSentence is text up to the end of its first sentence, past an opening too short to say anything.
func controlFirstSentence(text string) string {
	const short = 6
	for i, r := range text {
		end := i + utf8.RuneLen(r)
		switch r {
		case '。', '！', '？':
		case '.', '!', '?':
			if end < len(text) && text[end] != ' ' {
				continue
			}
		default:
			continue
		}
		if utf8.RuneCountInString(text[:i]) >= short {
			return text[:end]
		}
	}
	return text
}

// controlWhen is when at was, as short as it can be said at now: the time today, yesterday, the weekday in the week before, then the date.
func controlWhen(cx *core.Scope, at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at, now = at.In(time.Local), now.In(time.Local)
	day := func(t time.Time) time.Time { y, m, d := t.Date(); return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }
	switch days := int(day(now).Sub(day(at)).Hours() / 24); {
	case days <= 0:
		return strconv.Itoa(at.Hour()) + at.Format(":04")
	case days == 1:
		return locales.PhControlYesterday(cx)
	case days < 7:
		return [...]func(*core.Scope) string{locales.PhControlSun, locales.PhControlMon, locales.PhControlTue, locales.PhControlWed, locales.PhControlThu, locales.PhControlFri, locales.PhControlSat}[at.Weekday()](cx)
	}
	return locales.PhControlDate(cx, strconv.Itoa(int(at.Month())), strconv.Itoa(at.Day()))
}

// matches are the rows that answer the search, in the order of the list.
func (c *controlPage) matches() []state.ControlRow {
	query := strings.ToLower(strings.TrimSpace(c.query.Get()))
	var out []state.ControlRow
	for _, r := range c.app.Control.Rows.Get() {
		if query == "" || slices.ContainsFunc([]string{phone.RowName(r), phone.RowWork(r), phone.RowPlace(c.app, r), r.Session.Title, r.Session.LastUserText, r.Session.LastAssistantText}, func(s string) bool {
			return strings.Contains(strings.ToLower(s), query)
		}) {
			out = append(out, r)
		}
	}
	return out
}

// followTurns reads the timeline of the sessions at work near the top, which has what they do, and of those that failed, which has what to send again.
func (c *controlPage) followTurns() {
	c.cx.Effect(func() {
		var ids []string
		for _, r := range c.view().Rows {
			if len(ids) == controlFollowed {
				break
			}
			if r.HostID == "" && r.Session.ID != "" && (r.Kind == state.AttentionWorking || r.Kind == state.AttentionFailed) {
				ids = append(ids, r.Session.ID)
			}
		}
		c.cx.Untrack(func() {
			for _, id := range ids {
				if !c.followed[id] {
					c.followed[id] = true
					c.app.LoadTimeline(id)
				}
			}
		})
	})
}
