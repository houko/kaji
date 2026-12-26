package workspace

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneView is the page of the selected workspace: its conversation. Its tools are pages over it (PhonePane), which AppState.OpenPane opens. It leaves phone.PushPage out, as the composer follows the keyboard by itself while the transcript is dragged.
func PhoneView(cx *core.Scope, app *state.AppState) core.Node {
	t := newPhoneThread(cx, app)
	return core.View{Style: phone.Fill.Merge(core.Style{PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea}}), Children: []core.Node{
		ofWorkspace(cx, app, func(cx *core.Scope) core.Node {
			return core.View{TestID: "workspace-surface", Style: phone.Fill, Children: []core.Node{
				t.header(cx),
				phone.OfflineBar(cx, app),
				phoneNotices(cx, app),
				t.transcript(cx),
				t.composer.render(cx),
				t.sheets(cx),
			}}
		}),
	}}
}

// ofWorkspace is page once the host has sent the selected workspace, and a way back until then.
func ofWorkspace(cx *core.Scope, app *state.AppState, page func(*core.Scope) core.Node) core.Node {
	return core.Show{When: func() bool { return app.SelectedWorkspace() != nil }, Then: page, Else: func(cx *core.Scope) core.Node {
		return phone.PageHeader(cx, func() string { return locales.NavSpaces(cx) }, phone.Back(cx, app), nil)
	}}
}

// phoneThread is the conversation of the selected workspace as the phone shows it.
type phoneThread struct {
	*sessionConversation
	colors      phone.Colors
	entries     *core.Memo[[]chatview.PhoneEntry]
	entriesHost string
	entriesSess string
	// held is the turn that keeps its lines although it is done, as the user reads above its end.
	held *core.Signal[int64]
	// Each is about one message: its actions, and what they open.
	menu, selecting, rewinding, forking, ruling, details threadSheet
	// steps is the turn whose steps the sheet lists, and beside whether the sheet of what goes on beside the turn is open.
	steps             *core.Signal[int64]
	stepsOpen, asides *core.Signal[bool]
	// request is what the workspace asks, and requestBox where it stands in the transcript. offset and height are the transcript's.
	request        *core.Ref
	requestBox     *core.Signal[core.Bounds]
	offset, height *core.Signal[core.Points]
	// answered is the answer the user gave last in this turn.
	answered *core.Signal[state.HeldAnswer]
	// owned opens the list of what the user wrote.
	owned    *core.Signal[bool]
	composer *phoneComposer
	files    *turnFiles
}

func newPhoneThread(cx *core.Scope, app *state.AppState) *phoneThread {
	t := &phoneThread{
		sessionConversation: newSessionConversation(cx, app, app.SelectedSessionID.Get, chat.NewConversationState(cx)),
		colors:              phone.ColorsOf(cx),
		held:                core.NewSignal(cx, int64(0)),
		menu:                newThreadSheet(cx), selecting: newThreadSheet(cx), rewinding: newThreadSheet(cx), forking: newThreadSheet(cx), ruling: newThreadSheet(cx), details: newThreadSheet(cx),
		steps: core.NewSignal(cx, int64(0)), stepsOpen: core.NewSignal(cx, false), asides: core.NewSignal(cx, false), owned: core.NewSignal(cx, false),
		request: &core.Ref{}, requestBox: core.NewSignal(cx, core.Bounds{}), offset: core.NewSignal(cx, core.Points(0)), height: core.NewSignal(cx, core.Points(0)),
		answered: core.NewSignalFunc(cx, state.HeldAnswer{}, nil),
	}
	t.composer = newPhoneComposer(cx, t)
	t.files = newTurnFiles(cx, app, t.sessionConversation)
	translateArrivals(cx, t.sessionConversation, readableReply)
	t.entries = core.NewMemoFunc(cx, func() []chatview.PhoneEntry {
		t.entriesHost = app.ActiveHostID.Get()
		t.entriesSess = t.sessionID()
		held := t.held.Get()
		// Find reaches what a finished turn folded away.
		searching := t.conv.SearchOpen() && t.conv.Search().Query() != ""
		var unfolded func(int64) bool
		if searching {
			unfolded = func(int64) bool { return true }
		} else if held != 0 {
			unfolded = func(turn int64) bool { return turn == held }
		}
		return chatview.PhoneTurns(t.Timeline.Get(), t.Running(), t.working(), unfolded)
	}, nil)
	// A turn that ends folds only once the user is back at the end, so nothing moves under what they read.
	cx.Effect(func() {
		if !t.Running() {
			t.answered.Set(state.HeldAnswer{})
			if t.conv.AtLatest() {
				t.held.Set(0)
			}
			return
		}
		entries := t.entries.Get()
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].Kind == chatview.PhoneWork {
				t.held.Set(entries[i].Turn)
				return
			}
		}
	})
	// An answered request leaves a line behind while its turn goes on.
	cx.Effect(func() {
		if r, ok := app.Control.Current(); ok && t.Running() {
			if h, ok := app.Control.Held(r.Key); ok {
				h.At = cx.WallTime()
				t.answered.Set(h)
			}
		}
	})
	// Another session's conversation opens at its end, without the keyboard and without what was open over the last one.
	cx.Effect(func() {
		app.SelectedSessionID.Get()
		app.SelectedWorkspaceID.Get()
		cx.Untrack(func() {
			for _, s := range []threadSheet{t.menu, t.selecting, t.rewinding, t.forking, t.ruling, t.details} {
				s.close()
			}
			t.stepsOpen.Set(false)
			t.asides.Set(false)
			t.owned.Set(false)
			t.composer.steer.Set(false)
			t.answered.Set(state.HeldAnswer{})
			t.conv.CloseSearch()
			t.conv.JumpToLatest()
			t.composer.blur()
		})
	})
	// Asked for on the contact's page, find opens once the conversation is back on top.
	cx.Effect(func() {
		if find := app.Shell.FindInThread; find.Get() && t.onTop() {
			cx.Untrack(func() {
				find.Set(false)
				t.conv.OpenSearch()
			})
		}
	})
	return t
}

// onTop reports whether the conversation is the page that shows, and not one it opened over itself (tracked).
func (t *phoneThread) onTop() bool { return t.app.Shell.PhoneTop().Page == state.PhoneThread }

// threadRow is the row of the Control list the conversation belongs to, which names it (tracked). A mission's row carries who leads the latest mission of its workspace, and here the mission the conversation is about and whoever of its team it is with.
func threadRow(app *state.AppState) state.ControlRow {
	if r, ok := app.Control.Current(); ok {
		if studio := app.Shell.Studio.Get(); studio != nil {
			if it, who, ok := state.MissionOfSession(studio.Items(), app.SelectedSessionID.Get(), studio.Staff.Get()); ok {
				r.Mission, r.Staff = it, who
			}
		}
		return r
	}
	var r state.ControlRow
	if ws := app.SelectedWorkspace(); ws != nil {
		r.Workspace = *ws
	}
	if ag := app.SelectedSession(); ag != nil {
		r.Session = *ag
	}
	return r
}

func (t *phoneThread) header(cx *core.Scope) core.Node {
	app := t.app
	row := core.NewMemoFunc(cx, func() state.ControlRow { return threadRow(app) }, nil).Get
	return core.View{TestID: "mobile-workspace-header", Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
		phone.PushHeader{
			Title: func() string { return phone.RowName(row()) },
			Detail: func() string {
				r := row()
				// Another session of the workspace says which it is.
				if ag := app.SelectedSession(); ag != nil && ag.ID != r.Session.ID && strings.TrimSpace(ag.Title) != "" && ag.Title != phone.RowName(r) {
					return ag.Title
				}
				return cmp.Or(phone.RowWork(r), phone.RowPlace(app, r))
			},
			Avatar:   phone.RowAvatar(cx, app, row, phone.AvatarThread, t.colors.Background),
			OnTitle:  func() { app.Shell.OpenContact(core.Untracked(cx, row).Contact()) },
			TitleID:  "thread-contact",
			Waiting:  app.Control.WaitingElsewhere,
			Lined:    true,
			Trailing: t.diffButton(cx),
			Back:     phone.Back(cx, app),
		},
		core.Show{When: t.conv.SearchOpen, Then: t.findBar},
	}}
}

// phoneCounts are lines added and removed, each in its color and left out when there are none.
func phoneCounts(cx *core.Scope, id string, style core.Style, added, removed func() int) core.Node {
	colors := phone.ColorsOf(cx)
	count := func(sign string, n func() int, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return n() > 0 }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return sign + strconv.Itoa(n()) }, style, tint, 1)
		}}
	}
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexShrink: core.NoShrink}, Children: []core.Node{
		count("+", added, colors.AddText), count("−", removed, colors.DelText),
	}}
}

// countsLabel says the same to assistive technology.
func countsLabel(added, removed int) string {
	return "+" + strconv.Itoa(added) + " −" + strconv.Itoa(removed)
}

// diffButton opens the changes of the checkout. It is absent while there are none.
func (t *phoneThread) diffButton(cx *core.Scope) core.Node {
	app := t.app
	stat := func() (int, int) {
		if st := app.CheckoutStatus.Get(); st != nil {
			return st.Additions, st.Deletions
		}
		return 0, 0
	}
	added := func() int { n, _ := stat(); return n }
	removed := func() int { _, n := stat(); return n }
	counted := func() bool { return added()+removed() > 0 }
	// Binary files, new empty ones and changes of a file's mode have no lines to count, so an icon stands for them.
	return core.Show{When: func() bool { st := app.CheckoutStatus.Get(); return st != nil && (st.Dirty || counted()) }, Then: func(cx *core.Scope) core.Node {
		return base.Button{TestID: "thread-diff", LabelFunc: func() string {
			if !counted() {
				return locales.PhThreadViewChanges(cx)
			}
			return locales.PhThreadViewChanges(cx) + ", " + countsLabel(added(), removed())
		}, OnPress: func(core.PressEvent) { app.OpenPane(state.PaneDiff) },
			Style: core.Style{MinWidth: core.Pt(phone.Target), Height: core.Pt(phone.Target), Padding: core.Symmetric(0, 10), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: phone.Pressed(cx),
			Children: []core.Node{core.Show{When: counted, Then: func(cx *core.Scope) core.Node {
				return phoneCounts(cx, "", phone.TypeMonoName.Merge(core.Style{FontVariant: core.FontTabularNums}), added, removed)
			}, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.FileDiff, 22, t.colors.Muted) }}}}
	}}
}

// phoneFind is a bar that looks for a word in what the page shows. While it is open, back closes it and not the page. id starts the test ids of its parts.
type phoneFind struct {
	ID          string
	Value       func() string
	OnChange    func(string)
	Placeholder func() string
	// At is where among how many matches the page stands, and None whether there is nothing to step through.
	At         func() string
	None       func() bool
	Prev, Next func()
	Close      func()
}

func (f phoneFind) Render(cx *core.Scope) core.Node {
	colors, field := phone.ColorsOf(cx), &core.Ref{}
	cx.Post(field.Focus)
	phone.InPage(cx, func() bool { return true }, f.Close)
	return core.View{TestID: f.ID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.Edges{Left: phone.Inset, Right: 4, Top: 6, Bottom: 6}, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
		ui.Input{TestID: f.ID + "-input", Ref: field, Value: f.Value, OnChange: f.OnChange, OnSubmit: func(string) { f.Next() }, PlaceholderFunc: f.Placeholder, LabelFunc: f.Placeholder, Style: phone.Grow.Merge(core.Style{MinHeight: core.Pt(phone.Target), FontSize: 16}).Merge(phone.Rounded(phone.RadiusButton))},
		core.Show{When: func() bool { return f.Value() != "" }, Then: func(*core.Scope) core.Node {
			at := phone.Label(f.At, phone.TypeMeta.Merge(core.Style{Padding: core.Edges{Left: 8}, FlexShrink: core.NoShrink}), colors.Muted, 1)
			at.TestID = f.ID + "-count"
			return at
		}},
		phone.IconButton{TestID: f.ID + "-prev", Icon: lucide.ChevronUp, Label: func() string { return locales.PhThreadFindPrev(cx) }, Disabled: f.None, OnPress: f.Prev},
		phone.IconButton{TestID: f.ID + "-next", Icon: lucide.ChevronDown, Label: func() string { return locales.PhThreadFindNext(cx) }, Disabled: f.None, OnPress: f.Next},
		phone.IconButton{TestID: f.ID + "-close", Icon: lucide.X, Label: func() string { return locales.ActionClose(cx) }, OnPress: f.Close},
	}}
}

// matchAt says which of how many matches is the current one.
func matchAt(at, of int) string { return strconv.Itoa(at) + "/" + strconv.Itoa(of) }

// findBar looks for a word in the conversation.
func (t *phoneThread) findBar(cx *core.Scope) core.Node {
	search := t.conv.Search()
	return phoneFind{ID: "thread-find", Value: search.Query, OnChange: search.SetQuery, Placeholder: func() string { return locales.ChatFindPlaceholder(cx) },
		At: func() string { return matchAt(search.Selected(), search.Count()) }, None: func() bool { return search.Count() == 0 }, Prev: search.Previous, Next: search.Next, Close: t.conv.CloseSearch}
}

// phoneNotice is a bar over the conversation: what is wrong with the workspace or where it stands, and what to do about it.
type phoneNotice struct {
	TestID string
	Icon   phone.Icon
	Tint   func() core.Color
	// Busy turns the icon into a spinner.
	Busy func() bool
	Text func() string
	// Action is the bar's text action, nil or empty for none, and More are further ones under a menu.
	ActionID string
	Action   func() string
	Run      func()
	More     func() []phone.ActionRow
	// OnPress opens what the bar is about.
	OnPress func()
}

func (n phoneNotice) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	more := core.NewSignal(cx, false)
	icon := core.Node(theme.IconOf(n.Icon, 19, n.Tint))
	if n.Busy != nil {
		still := icon
		icon = core.Show{When: n.Busy, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: n.Tint} }, Else: func(*core.Scope) core.Node { return still }}
	}
	body := []core.Node{icon, phone.Label(n.Text, phone.TypeBody.Merge(phone.Grow), colors.Text, 3)}
	line := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11, MinHeight: core.Pt(52), Padding: core.Symmetric(6, 0)}
	kids := []core.Node{core.View{Style: phone.Grow.Merge(line), Children: body}}
	if n.OnPress != nil {
		kids[0] = base.Button{TestID: n.TestID + "-open", LabelFunc: n.Text, OnPress: func(core.PressEvent) { n.OnPress() }, Style: phone.Grow.Merge(line), StyleFunc: phone.Pressed(cx), Children: body}
	}
	if n.Action != nil {
		kids = append(kids, core.Show{When: func() bool { return n.Action() != "" }, Then: func(cx *core.Scope) core.Node { return phone.TextAction(cx, n.ActionID, n.Action, n.Run) }})
	}
	if n.More != nil {
		kids = append(kids, phone.IconButton{TestID: n.TestID + "-more", Icon: lucide.Ellipsis, Label: func() string { return locales.WorkspaceHeaderMore(cx) }, OnPress: func() { more.Set(true) }},
			phone.Sheet{TestID: n.TestID + "-sheet", Open: more.Get, OnClose: func() { more.Set(false) }, Title: n.Text, NoTitle: true, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
				var rows []core.Node
				for _, r := range n.More() {
					run := r.OnPress
					r.OnPress = func() { more.Set(false); run() }
					rows = append(rows, r)
				}
				return phone.Actions(cx, rows...)
			})}})
	}
	return core.View{TestID: n.TestID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Margin: core.Edges{Left: phone.DeckInset, Right: phone.DeckInset, Bottom: 4}, Padding: core.Edges{Left: 14, Right: 6}, FlexShrink: core.NoShrink}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface2), Children: kids}
}

// phoneNotices are the bars over the conversation, the most pressing first: those of the status bar, a review of the session's work, the session a sub-agent works for, and the other worktree a session works in.
func phoneNotices(cx *core.Scope, app *state.AppState) core.Node {
	notices := core.NewMemoFunc(cx, func() []workspaceNotice {
		ws := app.SelectedWorkspace()
		var mirror *protocol.MirrorSnapshot
		if ws != nil {
			mirror = app.Mirror.ForWorkspace(*ws)
		}
		return workspaceNotices(ws, app.SelectedWorkspaceRecovery(), app.SelectedWorkspaceSetup(), mirror)
	}, slices.Equal).Get
	return core.Group{
		core.Each(notices, func(n workspaceNotice) int { return int(n) }, func(cx *core.Scope, item func() workspaceNotice, _ func() int) core.Node {
			return phoneStatusNotice(cx, app, core.Untracked(cx, item))
		}),
		phoneReviewNotice(cx, app),
		phoneParentNotice(cx, app),
		phoneFolderNotice(cx, app),
	}
}

func phoneStatusNotice(cx *core.Scope, app *state.AppState, n workspaceNotice) core.Node {
	colors := phone.ColorsOf(cx)
	selected := func(run func(id string)) func() {
		return func() {
			if id := app.SelectedWorkspaceID.GetUntracked(); id != "" {
				run(id)
			}
		}
	}
	switch n {
	case noticeUntrusted:
		return phoneNotice{TestID: "untrusted-workspace-banner", Icon: lucide.ShieldAlert, Tint: colors.Waiting, Text: func() string {
			ws := app.SelectedWorkspace()
			if ws == nil || ws.UntrustedSource == nil {
				return ""
			}
			return locales.WorkspaceUntrustedBanner(cx, strconv.Itoa(ws.UntrustedSource.Number), ws.UntrustedSource.HeadRepository)
		}, ActionID: "btn-trust-workspace", Action: func() string { return locales.WorkspaceTrustAction(cx) }, Run: selected(app.TrustWorkspace)}
	case noticeRecovery:
		rec := app.SelectedWorkspaceRecovery
		return phoneNotice{TestID: "workspace-recovery-banner", Icon: lucide.FolderX, Tint: colors.Waiting, Text: func() string {
			if r := rec(); r != nil {
				return recoveryMessage(cx, app.SelectedWorkspace(), r)
			}
			return ""
		}, ActionID: "btn-restore-worktree", Action: func() string {
			if r := rec(); r != nil && r.Kind == protocol.RecoveryKindRecoverable {
				return locales.RecoveryRestoreWorktree(cx)
			}
			return ""
		}, Run: selected(app.RestoreWorkspace)}
	case noticeSetup:
		status := func() protocol.WorkspaceSetupStatus {
			if snap := app.SelectedWorkspaceSetup(); snap != nil {
				return snap.Status
			}
			return ""
		}
		return phoneNotice{TestID: "workspace-setup-banner", Tint: func() core.Color {
			switch status() {
			case protocol.SetupRunning:
				return colors.Up()
			case protocol.SetupFailed:
				return colors.Danger()
			}
			return colors.Waiting()
		}, Icon: func() *core.SVG {
			if status() == protocol.SetupFailed {
				return lucide.CircleX()
			}
			return lucide.ShieldAlert()
		}, Busy: func() bool { return status() == protocol.SetupRunning }, Text: func() string {
			switch status() {
			case protocol.SetupRunning:
				return locales.SetupBannerRunning(cx)
			case protocol.SetupFailed:
				return locales.SetupBannerFailed(cx)
			}
			return locales.SetupBannerBlocked(cx)
		}, ActionID: "btn-setup-banner-run", Action: func() string {
			switch status() {
			case protocol.SetupRunning:
				return ""
			case protocol.SetupBlocked:
				return locales.SetupRun(cx)
			}
			return locales.SetupRunAgain(cx)
		}, Run: selected(app.RunWorkspaceSetup), OnPress: func() { app.Shell.OpenPhoneDetail(state.PhoneThreadDetail, "setup") }}
	case noticeMirror:
		mirror := func() protocol.MirrorSnapshot {
			if ws := app.SelectedWorkspace(); ws != nil {
				if m := app.Mirror.ForWorkspace(*ws); m != nil {
					return *m
				}
			}
			return protocol.MirrorSnapshot{}
		}
		paused := func() bool { return mirror().State == protocol.MirrorPaused }
		id := func() string { return core.Untracked(cx, mirror).ID }
		return phoneNotice{TestID: "workspace-mirror-bar", Icon: func() *core.SVG {
			if paused() {
				return lucide.CirclePause()
			}
			return lucide.FolderSync()
		}, Tint: func() core.Color {
			if paused() {
				return colors.Waiting()
			}
			return colors.Muted()
		}, Text: func() string { return mirrorStatusText(cx, app, mirror()) }, ActionID: "workspace-mirror-pause", Action: func() string {
			switch mirror().State {
			case protocol.MirrorPaused:
				return locales.WorkspaceMirrorResume(cx)
			case protocol.MirrorApplied:
				return ""
			}
			return locales.WorkspaceMirrorPause(cx)
		}, Run: func() { app.Mirror.SetPaused(id(), !core.Untracked(cx, paused)) }, More: func() []phone.ActionRow {
			rows := []phone.ActionRow{{TestID: "workspace-mirror-stop", Icon: lucide.CircleStop, Danger: true, Text: func() string { return locales.WorkspaceMirrorStop(cx) }, OnPress: func() { app.Mirror.Stop(id(), false) }}}
			if branch := mirror().OriginalBranch; branch != "" {
				rows = append(rows, phone.ActionRow{TestID: "workspace-mirror-restore", Icon: lucide.Undo2, Text: func() string { return locales.WorkspaceMirrorStopRestore(cx, branch) }, OnPress: func() { app.Mirror.Stop(id(), true) }})
			}
			return rows
		}}
	}
	return phoneNotice{TestID: "archived-workspace-banner", Icon: lucide.Archive, Tint: colors.Muted, Text: func() string { return locales.ArchivedWorkspaceBanner(cx) }, ActionID: "btn-unarchive-workspace", Action: func() string { return locales.ActionUnarchive(cx) }, Run: selected(app.UnarchiveWorkspace)}
}

// phoneReviewNotice is the review of the session's changes by another session: that it runs, and what it found.
func phoneReviewNotice(cx *core.Scope, app *state.AppState) core.Node {
	current := core.NewMemo(cx, func() *protocol.ReviewRun { return app.Reviews.ForSession(app.SelectedSessionID.Get()) }).Get
	return core.Show{When: func() bool { return current() != nil }, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		run := func() protocol.ReviewRun {
			if r := current(); r != nil {
				return *r
			}
			return protocol.ReviewRun{}
		}
		sends := func() bool {
			r := run()
			return r.Finished() && r.Findings.Total > 0 && r.SentAt.IsZero() && !r.SendPending
		}
		open := func() {
			if r := core.Untracked(cx, run); r.Finished() && r.Findings.Total > 0 {
				app.Reviews.OpenInDiff(r)
			} else {
				app.Reviews.OpenReviewer(r)
			}
		}
		passed := func() bool {
			r := run()
			return r.Status != protocol.ReviewStatusStopped && r.Verdict == protocol.ReviewVerdictPass
		}
		return phoneNotice{TestID: "review-card", Icon: func() *core.SVG {
			if passed() {
				return lucide.CircleCheck()
			}
			return lucide.ScanSearch()
		}, Tint: func() core.Color {
			if passed() {
				return colors.Up()
			}
			return colors.Muted()
		}, Busy: func() bool { r := run(); return !r.Finished() }, Text: func() string {
			r := run()
			switch {
			case r.Finished() && r.SendPending:
				return reviewCardText(cx, r) + " · " + locales.ReviewSendPending(cx)
			case r.Finished():
				return reviewCardText(cx, r)
			case r.Findings.Total > 0:
				return locales.ReviewProgress(cx, r.Findings.Total)
			}
			return locales.ReviewRunning(cx)
		}, ActionID: "review-send", Action: func() string {
			if sends() {
				return locales.ReviewSendToSession(cx)
			}
			return ""
		}, Run: func() { app.Reviews.SendToSession(core.Untracked(cx, run).ID) }, OnPress: open, More: func() []phone.ActionRow {
			rows := []phone.ActionRow{{TestID: "review-open-reviewer", Icon: lucide.Bot, Text: func() string { return locales.ReviewOpenReviewer(cx) }, OnPress: func() { app.Reviews.OpenReviewer(core.Untracked(cx, run)) }}}
			if r := run(); r.Finished() {
				rows = append(rows, phone.ActionRow{TestID: "review-dismiss", Icon: lucide.X, Text: func() string { return locales.ReviewDismiss(cx) }, OnPress: func() { app.Reviews.Dismiss(r.ID) }})
			}
			return rows
		}}
	}}
}

// phoneParentNotice leads a sub-agent's conversation back to the session it works for, and can make it independent.
func phoneParentNotice(cx *core.Scope, app *state.AppState) core.Node {
	parent := core.NewMemo(cx, func() string {
		if ag := app.SelectedSession(); ag != nil {
			return ag.ParentSessionID
		}
		return ""
	}).Get
	return core.Show{When: func() bool { return parent() != "" }, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		sure := core.NewSignal(cx, false)
		// asked is the session the question is about: a notification can put another one on screen before the answer.
		asked := ""
		return core.Group{
			phoneNotice{TestID: "subagent-parent", Icon: lucide.CornerLeftUp, Tint: colors.Muted, Text: func() string {
				if a := app.Session(parent()); a != nil && strings.TrimSpace(a.Title) != "" {
					return a.Title
				}
				return locales.SubagentParent(cx)
			}, OnPress: func() { app.OpenTaskEntry(state.TaskEntry{SessionID: core.Untracked(cx, parent)}) }, ActionID: "subagent-parent-detach", Action: func() string { return locales.SubagentDetach(cx) }, Run: func() {
				asked = app.SelectedSessionID.GetUntracked()
				sure.Set(true)
			}},
			phoneConfirm(cx, "subagent-parent-detach", sure, locales.SubagentDetachTitle, locales.SubagentDetach, func() { app.DetachSubagent(asked) }),
		}
	}}
}

// phoneConfirm asks before run.
func phoneConfirm(cx *core.Scope, id string, open *core.Signal[bool], title, action func(*core.Scope) string, run func()) core.Node {
	return ui.AlertDialog{TestID: id + "-dialog", Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, TitleFunc: func() string { return title(cx) }, Actions: []ui.AlertAction{
		{TestID: id + "-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }},
		{TestID: id + "-confirm", Variant: ui.ButtonPrimary, TextFunc: func() string { return action(cx) }, OnPress: run},
	}}
}
