package thread

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneShip runs the next delivery step from wherever a page offers it, and asks first where that step needs it.
type phoneShip struct {
	app *state.AppState
	// asking is the step that waits for a yes, and output whether the sheet with the failure in full is open.
	asking *core.Signal[state.ShipStep]
	asked  workspace.ShipTarget // what it asks about
	method *core.Signal[string]
	asks   *core.Signal[bool]
	output *core.Signal[bool]
}

func newPhoneShip(cx *core.Scope, app *state.AppState) *phoneShip {
	s := &phoneShip{app: app, asking: core.NewSignal(cx, state.ShipStep{}), method: core.NewSignal(cx, core.Untracked(cx, app.MergeMethod.Get)), asks: core.NewSignal(cx, false), output: core.NewSignal(cx, false)}
	// The page can go on with another checkout, whose change request a yes must not merge.
	cx.Effect(func() {
		app.CheckoutID()
		cx.Untrack(func() {
			s.asks.Set(false)
			s.output.Set(false)
		})
	})
	return s
}

// text names a step (tracked).
func (s *phoneShip) text(cx *core.Scope, step state.ShipStep) string {
	switch step.Kind {
	case state.ShipCommitPush:
		return locales.PhThreadShip(cx)
	case state.ShipPushPR, state.ShipCreatePR:
		return locales.ShipCreatePR(cx, workspace.ChangeRequestAbbrev(s.app))
	case state.ShipMerge:
		return locales.PhThreadMerge(cx)
	case state.ShipFixChecks:
		return locales.PhThreadFix(cx)
	}
	return workspace.ShipStepLabel(cx, s.app, step, workspace.ChangeRequestAbbrev(s.app))
}

func (s *phoneShip) press(cx *core.Scope, step state.ShipStep) {
	if step.Disabled() || core.Untracked(cx, s.app.Ship.Running) {
		return
	}
	s.app.Ship.Dismiss()
	if !step.Confirm {
		workspace.RunShipStep(cx, s.app, workspace.ShipTargetNow(cx, s.app), step, s.method.GetUntracked())
		return
	}
	s.method.Set(core.Untracked(cx, s.app.MergeMethod.Get))
	s.asked = workspace.ShipTargetNow(cx, s.app)
	s.asking.Set(step)
	s.asks.Set(true)
}

// button is the next step, whose failure it tries again.
func (s *phoneShip) button(cx *core.Scope) phone.Button {
	next := s.app.Ship.Next
	return phone.Button{TestID: "ship-primary", Kind: phone.Primary, Text: func() string { return s.text(cx, next()) }, LabelFunc: func() string {
		if s.app.Ship.Running() {
			return workspace.ShipProgressLabel(cx, s.app.Ship.Current(), s.app, workspace.ChangeRequestAbbrev(s.app))
		}
		return s.text(cx, next())
	}, Busy: s.app.Ship.Running, Disabled: func() bool { return next().Disabled() || !phone.Online(s.app) }, OnPress: func() { s.press(cx, core.Untracked(cx, next)) }}
}

func (s *phoneShip) failed() bool { return s.app.Ship.Current().Phase == state.ShipFailed }

// failure says in full why the last step failed, and leads to what the tools printed.
func (s *phoneShip) failure(cx *core.Scope, lines int) core.Node {
	colors := phone.ColorsOf(cx)
	return core.Show{When: s.failed, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "ship-error", Style: core.Style{Gap: 2}, Children: []core.Node{
			phone.Label(func() string {
				if err := s.app.Ship.Current().Err; err != nil {
					return workspace.DescribeErr(cx, err)
				}
				return ""
			}, phone.TypeBody, colors.Danger, lines),
			core.Show{When: func() bool { return s.app.Ship.Current().Output != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, Margin: core.Symmetric(0, -8)}, Children: []core.Node{phone.TextAction(cx, "ship-show-output", func() string { return locales.ShipShowOutput(cx) }, func() { s.output.Set(true) })}}
			}},
		}}
	}}
}

// layers are what the ship opens over its page. Each page that offers it mounts them once.
func (s *phoneShip) layers(cx *core.Scope) core.Node {
	step := s.asking.Get
	merges := func() bool { return step().Kind == state.ShipMerge }
	run := func() {
		s.asks.Set(false)
		ask := s.asking.GetUntracked()
		if ask.Kind == state.ShipMerge {
			_ = s.app.MergeMethod.Set(s.method.GetUntracked())
		}
		cx.PlayHaptic(core.HapticSuccess)
		workspace.RunShipStep(cx, s.app, s.asked, ask, s.method.GetUntracked())
	}
	return core.Group{
		phone.Sheet{TestID: "ship-merge-sheet", Open: func() bool { return s.asks.Get() && merges() }, OnClose: func() { s.asks.Set(false) }, Title: func() string {
			if pr := s.app.Ship.ChangeRequest(); pr != nil {
				return locales.PhThreadMergeAsk(cx, workspace.ChangeRequestRef(pr.Forge, pr.Number))
			}
			return locales.PhThreadMerge(cx)
		}, Children: []core.Node{
			core.Func(func(cx *core.Scope) core.Node {
				rows := make([]core.Node, len(workspace.ShipMergeMethods))
				for i, m := range workspace.ShipMergeMethods {
					rows[i] = phone.ActionRow{TestID: "ship-confirm-method-" + m, Text: func() string { return workspace.ShipMergeLabel(cx, m) }, Checked: func() bool { return s.method.Get() == m }, OnPress: func() { s.method.Set(m) }}
				}
				return phone.Actions(cx, rows...)
			}),
			phone.Pad(8, phone.Button{TestID: "ship-confirm-run", Kind: phone.Primary, Text: func() string { return locales.PhThreadMerge(cx) }, OnPress: run}),
		}},
		ui.AlertDialog{TestID: "ship-confirm", Open: func() bool { return s.asks.Get() && !merges() }, OnOpenChange: func(v bool, _ base.Reason) { s.asks.Set(v) }, TitleFunc: func() string { return s.text(cx, step()) }, DescriptionFunc: func() string { return workspace.ShipConfirmTarget(s.app, step()) }, Actions: []ui.AlertAction{
			{TestID: "ship-confirm-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }},
			{TestID: "ship-confirm-step", Variant: ui.ButtonPrimary, TextFunc: func() string { return s.text(cx, step()) }, OnPress: run},
		}},
		phone.Sheet{TestID: "ship-output-dialog", Open: s.output.Get, OnClose: func() { s.output.Set(false) }, Title: func() string { return locales.ShipOutputTitle(cx) }, Children: []core.Node{
			phone.Pad(0, phone.MonoBox(cx, "ship-output", func() string { return strings.TrimSpace(s.app.Ship.Current().Output) })),
		}},
	}
}

// checksText says how the change request's checks stand, "" without any.
func checksText(cx *core.Scope, pr protocol.PullRequestInfo) string {
	switch p := state.NewPRState(&pr); {
	case p.ChecksFailed > 0:
		return locales.PhThreadChecksFailed(cx, p.ChecksFailed)
	case p.ChecksPending > 0:
		return locales.PhThreadChecksRunning(cx)
	case p.ChecksPassed > 0:
		return locales.PhThreadChecksAll(cx, p.ChecksPassed)
	}
	return ""
}

// phoneChangeRequest is the line of a change request: its number and how it stands. It opens its page.
func phoneChangeRequest(cx *core.Scope, app *state.AppState, id string, press func()) core.Node {
	colors := phone.ColorsOf(cx)
	pr := func() protocol.PullRequestInfo {
		if p := app.Ship.ChangeRequest(); p != nil {
			return *p
		}
		return protocol.PullRequestInfo{}
	}
	merged := func() bool { p := pr(); return state.NewPRState(&p).Merged() }
	ref := func() string { p := pr(); return workspace.ChangeRequestRef(p.Forge, p.Number) }
	title := func() string {
		if merged() {
			return locales.PhThreadMerged(cx, ref())
		}
		return ref()
	}
	detail := func() string {
		p := pr()
		switch step := app.Ship.Next(); {
		case merged():
			return ""
		case step.DisabledReason == state.ShipBlockDraft, step.DisabledReason == state.ShipBlockNotMergeable:
			return step.ReasonText(locales.For(cx))
		}
		if text := checksText(cx, p); text != "" {
			return text
		}
		return p.Title
	}
	tint := func() core.Color {
		switch p := pr(); {
		case merged():
			return colors.Muted()
		case state.NewPRState(&p).ChecksFailed > 0:
			return colors.Danger()
		}
		return colors.Up()
	}
	return base.Button{TestID: id, LabelFunc: func() string { return strings.TrimSuffix(title()+", "+detail(), ", ") }, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(phone.Target)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
			theme.IconOf(func() *core.SVG {
				if merged() {
					return lucide.GitMerge()
				}
				return lucide.GitPullRequest()
			}, 21, tint),
			core.View{Style: phone.Grow, Children: []core.Node{
				phone.Label(title, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}), colors.Text, 1),
				core.Show{When: func() bool { return detail() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(detail, phone.TypeMeta, colors.Muted, 2) }},
			}},
			theme.Icon(lucide.ChevronRight, 18, colors.Faint),
		}}
}

// delivery is where the work goes once the session is done: the change request and the one next step. It gives way to the turn and to what the session asks.
func (t *phoneThread) delivery(cx *core.Scope) core.Node {
	app, colors, ship := t.App, t.colors, newPhoneShip(cx, t.App)
	busy := func() bool { return app.Ship.Running() || ship.failed() }
	merged := func() bool {
		st := app.CheckoutStatus.Get()
		return app.Ship.Next().Kind == state.ShipArchive && st != nil && !st.Dirty && !busy()
	}
	shown := func() bool {
		if len(t.entries.Get()) == 0 || t.Running() || len(app.Control.Requests()) > 0 {
			return false
		}
		return app.Ship.Delivers() || busy()
	}
	status := func() string {
		if app.Ship.Running() {
			return workspace.ShipProgressLabel(cx, app.Ship.Current(), app, workspace.ChangeRequestAbbrev(app))
		}
		return app.Ship.Next().ReasonText(locales.For(cx))
	}
	return core.Group{
		core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "thread-delivery", Style: core.Style{Padding: core.All(14), Gap: 12}.Merge(phone.Rounded(phone.RadiusDeck)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
				core.Show{When: func() bool { return app.Ship.ChangeRequest() != nil }, Then: func(cx *core.Scope) core.Node {
					return phoneChangeRequest(cx, app, "thread-pr", func() { app.OpenPane(state.PaneGit) })
				}, Else: func(cx *core.Scope) core.Node {
					return t.branch(cx, status)
				}},
				// The card of a failed git step already says what went wrong.
				core.Show{When: func() bool { return app.GitRecovery.Active() == nil }, Then: func(cx *core.Scope) core.Node { return ship.failure(cx, 0) }},
				core.Show{When: func() bool { return !merged() }, Then: func(cx *core.Scope) core.Node {
					return phone.Halves(cx, phone.Button{TestID: "thread-view-changes", Text: func() string { return locales.PhThreadViewChanges(cx) }, OnPress: func() { app.OpenPane(state.PaneDiff) }}, ship.button(cx))
				}},
			}}
		}},
		ship.layers(cx),
	}
}

// branch heads the delivery before there is a change request: the branch, and what runs or stands in the way.
func (t *phoneThread) branch(cx *core.Scope, status func() string) core.Node {
	app, colors := t.App, t.colors
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(phone.Target)}, Children: []core.Node{
		theme.Icon(lucide.GitBranch, 21, colors.Muted),
		core.View{Style: phone.Grow, Children: []core.Node{
			phone.Label(func() string {
				if st := app.CheckoutStatus.Get(); st != nil {
					return st.Branch
				}
				return ""
			}, phone.TypeMonoName, colors.Text, 1),
			core.Show{When: func() bool { return status() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(status, phone.TypeMeta, colors.Muted, 2) }},
		}},
	}}
}

// filesShown is how many changed files a card lists before the rest hides behind one line.
const filesShown = 4

// turnFiles are the files the latest finished turn changed, which the host lists on request.
type turnFiles struct {
	turn  *core.Signal[string]
	files *core.Signal[[]protocol.CheckoutDiffFile]
}

func newTurnFiles(cx *core.Scope, app *state.AppState, c *workspace.SessionConversation) *turnFiles {
	f := &turnFiles{turn: core.NewSignal(cx, ""), files: core.NewSignalFunc(cx, []protocol.CheckoutDiffFile(nil), nil)}
	latest := core.NewMemo(cx, func() state.TurnDiff {
		for _, t := range app.DiffReview.Turns.Get() {
			if !t.Running() && t.Stat != nil && t.Stat.Files > 0 {
				return t
			}
		}
		return state.TurnDiff{}
	})
	cx.Effect(func() {
		t := latest.Get()
		if t.TurnID == "" || !phone.Online(app) || t.TurnID == f.turn.GetUntracked() {
			return
		}
		ws, cl := core.Untracked(cx, app.SelectedWorkspace), app.Client()
		if ws == nil || cl == nil {
			return
		}
		ctx, cancel := context.WithTimeout(cx.Context(), 20*time.Second)
		cx.Cleanup(cancel)
		req := protocol.CheckoutDiffRequest{Cwd: ws.Cwd, Mode: protocol.DiffModeTurn, FromRef: t.FromRef, ToRef: t.ToRef}
		go func() {
			res, err := cl.CheckoutDiff(ctx, req)
			if err != nil || res.Error != nil {
				return
			}
			cx.Post(func() {
				if ctx.Err() == nil {
					f.files.Set(res.Files)
					f.turn.Set(t.TurnID)
				}
			})
		}()
	})
	return f
}

// shortPath keeps a file's folder and name, which tell files apart, of a path that is too long for a line.
func shortPath(p string) string {
	if parts := strings.Split(p, "/"); len(parts) > 2 {
		return "…/" + path.Join(parts[len(parts)-2:]...)
	}
	return p
}

// filesCard is what a finished turn changed: its files where the host listed them, or their number. Each opens the changes of that turn.
func (t *phoneThread) filesCard(cx *core.Scope, item func() chatview.PhoneEntry) core.Node {
	app, colors := t.App, t.colors
	turn := core.Untracked(cx, item).Row.Item.TurnID
	open := func(file string) {
		app.DiffReview.TurnID.Set(turn)
		app.DiffMode.Set(protocol.DiffModeTurn)
		app.OpenPane(state.PaneDiff)
		app.SelectedDiffPath.Set(file)
	}
	line := func(cx *core.Scope, id string, text func() string, mono bool, added, removed func() int, press func()) core.Node {
		style := phone.TypeMonoName
		if !mono {
			style = phone.TypeLabel
		}
		return base.Button{TestID: id, LabelFunc: func() string { return text() + ", " + countsLabel(added(), removed()) }, OnPress: func(core.PressEvent) { press() },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(6, 14)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
				phone.Label(text, style.Merge(phone.Grow), colors.Text, 1), reviewui.PhoneCounts(cx, "", phone.TypeMonoName, added, removed), theme.Icon(lucide.ChevronRight, 17, colors.Faint),
			}}
	}
	stat := func() protocol.TurnDiffStat {
		if d := item().Row.Item.TurnDiff; d != nil {
			return *d
		}
		return protocol.TurnDiffStat{}
	}
	card := core.Style{Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard))
	return core.View{TestID: "thread-files", Style: card, StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		core.Show{When: func() bool { return turn != "" && t.files.turn.Get() == turn }, Then: func(cx *core.Scope) core.Node {
			more := func() int { return len(t.files.files.Get()) - filesShown }
			return core.Group{
				core.Each(func() []protocol.CheckoutDiffFile {
					all := t.files.files.Get()
					return all[:min(len(all), filesShown)]
				}, func(f protocol.CheckoutDiffFile) string { return f.Path }, func(cx *core.Scope, f func() protocol.CheckoutDiffFile, i func() int) core.Node {
					file := core.Untracked(cx, f).Path
					return core.View{Children: []core.Node{
						core.Show{When: func() bool { return i() > 0 }, Then: func(cx *core.Scope) core.Node { return phone.HairlineAt(cx, func() core.Points { return 0 }) }},
						line(cx, "thread-file", func() string { return shortPath(file) }, true, func() int { return f().Additions }, func() int { return f().Deletions }, func() { open(file) }),
					}}
				}),
				core.Show{When: func() bool { return more() > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.View{Children: []core.Node{phone.HairlineAt(cx, func() core.Points { return 0 }), line(cx, "thread-files-all", func() string { return locales.PhThreadAllFiles(cx, stat().Files) }, false, func() int { return stat().Additions }, func() int { return stat().Deletions }, func() { open("") })}}
				}},
			}
		}, Else: func(cx *core.Scope) core.Node {
			return line(cx, "thread-files-all", func() string { return locales.PhThreadFiles(cx, stat().Files) }, false, func() int { return stat().Additions }, func() int { return stat().Deletions }, func() { open("") })
		}},
	}}
}
