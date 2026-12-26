package workspace

import (
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shipMergeMethods are the merge methods in the order Tab steps through them.
var shipMergeMethods = []string{protocol.MergeMethodSquash, protocol.MergeMethodMerge, protocol.MergeMethodRebase}

// shipActionView is what the Ship primary action shows: the step the button runs and its menu.
type shipActionView struct {
	primary state.ShipStep
	menu    []state.ShipStep
}

// PrimaryAction is the Ship primary action: a button whose text is the next delivery step state.ShipAction derives from the checkout, a ▾ menu of the other steps, a confirmation layer anchored on the button for the steps that ask first, and the run's progress, result or readable failure in place.
func PrimaryAction(cx *core.Scope, app *state.AppState) core.Node {
	return shipControls(cx, app, shipPanel)
}

type shipPlacement int

const (
	shipToolbar shipPlacement = iota
	shipPanel
)

func shipControls(cx *core.Scope, app *state.AppState, placement shipPlacement) core.Node {
	colors := ui.ColorsOf(cx)
	view := core.NewMemoFunc(cx, func() shipActionView {
		p, m := app.Ship.Action()
		return shipActionView{primary: p, menu: m}
	}, nil)
	confirming := core.NewSignal[*state.ShipStep](cx, nil)
	var asked shipTarget // what the confirmation asks about
	// A clean branch needs only its menu in the toolbar. Keep progress, errors, the result link and any open confirmation visible.
	synced := core.NewMemo(cx, func() bool {
		return placement == shipToolbar && confirming.Get() == nil && app.Ship.Current().Phase == state.ShipIdle && view.Get().primary.DisabledReason == state.ShipBlockUpToDate
	})
	// A waiting request has its card, and a running session the composer's Stop, unless the composer is hidden or a draft turns that Stop into Send.
	details := toolDetails.Use(cx)
	quiet := core.NewMemo(cx, func() bool {
		step, run := view.Get().primary, app.Ship.Current().Phase
		if !step.AboutSession() || confirming.Get() != nil || run == state.ShipRunning || run == state.ShipFailed {
			return false
		}
		drafting := strings.TrimSpace(app.ComposerDraft.Get()) != "" || len(app.PendingAttachments.Get()) > 0 || len(app.Chat.Uploads()) > 0
		return step.Kind != state.ShipStop || details() && app.ActivePane.Get() != state.PaneDesign && !drafting
	})
	method := core.NewSignal(cx, core.Untracked(cx, app.MergeMethod.Get))
	outputOpen := core.NewSignal(cx, false)
	anchor := &core.Ref{}
	// The layer belongs to the checkout it opened in.
	cx.Effect(func() {
		app.CheckoutID()
		cx.Untrack(func() { confirming.Set(nil) })
	})

	cr := func() string { return changeRequestAbbrev(app) }
	run := func(in shipTarget, step state.ShipStep) { runShipStep(cx, app, in, step, method.GetUntracked()) }
	press := func(step state.ShipStep) {
		if step.Disabled() || app.Ship.Running() {
			return
		}
		if step.Confirm {
			method.Set(core.Untracked(cx, app.MergeMethod.Get))
			asked = shipTargetNow(cx, app)
			confirming.Set(&step)
			return
		}
		run(shipTargetNow(cx, app), step)
	}
	confirm := func() {
		step := confirming.GetUntracked()
		if step == nil {
			return
		}
		confirming.Set(nil)
		if step.Kind == state.ShipMerge {
			_ = app.MergeMethod.Set(method.GetUntracked())
		}
		run(asked, *step)
	}
	failed := func() bool { return app.Ship.Current().Phase == state.ShipFailed }
	pressPrimary := func() {
		if failed() {
			app.Ship.Dismiss()
		}
		press(view.GetUntracked().primary)
	}
	// ship.primary presses the button, as a click does.
	cx.Effect(func() {
		if app.Ship.PressPrimary.Get() {
			cx.Untrack(func() {
				app.Ship.PressPrimary.Set(false)
				pressPrimary()
			})
		}
	})

	outer := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0), FlexShrink: core.NoShrink}
	buttons := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink}
	// A failed run turns the button red with what failed; pressing it clears the failure and runs the next step again.
	primary := core.Show{
		When: failed,
		Then: func(cx *core.Scope) core.Node {
			return motion.Action{
				Ref:    anchor,
				TestID: "ship-primary",
				TextFunc: func() string {
					return locales.ShipFailed(cx, shipFailedStep(cx, app, app.Ship.Current().Kind, cr()))
				},
				Icon:    lucide.CircleX,
				Variant: ui.ButtonDanger,
				Size:    ui.SizeSmall,
				OnPress: pressPrimary,
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return motion.Action{
				Ref:           anchor,
				TestID:        "ship-primary",
				TextFunc:      func() string { return shipStepLabel(cx, app, view.Get().primary, cr()) },
				Icon:          func() *core.SVG { return shipStepIcon(view.Get().primary.Kind)() },
				Variant:       ui.ButtonPrimary,
				Size:          ui.SizeSmall,
				Busy:          app.Ship.Running,
				BusyLabelFunc: func() string { return shipProgressLabel(cx, app.Ship.Current(), app, cr()) },
				Disabled:      func() bool { return view.Get().primary.Disabled() },
				OnPress:       pressPrimary,
			}
		},
	}
	menu := shipMenu(cx, app, view, press, outputOpen, cr)
	var actions core.Node = menu
	if placement == shipToolbar {
		actions = toolbarShipMenu(cx, menu, synced.Get)
	}
	return core.View{
		TestID: "ship-action",
		Style:  outer,
		// A folder with repositories has nothing to push itself; the header shows their number instead, and the actions return with a chosen repository.
		StyleFunc: func() core.Style {
			if app.HoldsRepositories() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		},
		Children: []core.Node{
			core.View{
				Style: buttons,
				Children: []core.Node{
					core.Show{When: func() bool { return !synced.Get() && !quiet.Get() }, Then: func(*core.Scope) core.Node { return primary }},
					actions,
				},
			},
			core.Show{
				When: func() bool { return !synced.Get() },
				Then: func(cx *core.Scope) core.Node { return shipStatusText(cx, app, view, colors) },
			},
			motion.Reveal{
				When: func() bool { return confirming.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					return shipConfirmLayer(cx, app, anchor, confirming, method, confirm, cr)
				},
			},
			shipOutputDialog(cx, app, outputOpen),
		},
	}
}

// changeRequestAbbrev is the checkout's forge word for a change request: PR, or MR on GitLab.
func changeRequestAbbrev(app *state.AppState) string {
	st := app.CheckoutStatus.Get()
	switch {
	case st != nil && st.PullRequest != nil && st.PullRequest.Forge != "":
		return protocol.LookupForgeDefinition(st.PullRequest.Forge).ChangeRequestAbbrev
	case st != nil && st.Forge != nil:
		return protocol.LookupForgeDefinition(st.Forge.ID).ChangeRequestAbbrev
	}
	return protocol.LookupForgeDefinition("github").ChangeRequestAbbrev
}

// changeRequestRef names a change request as "PR #91" or "MR !9".
func changeRequestRef(forge string, number int) string {
	def := protocol.LookupForgeDefinition(forge)
	if forge == "" {
		def = protocol.LookupForgeDefinition("github")
	}
	return def.ChangeRequestAbbrev + " " + def.ChangeRequestPrefix + strconv.Itoa(number)
}

// shipMergeLabel is Merge's text for a merge method.
func shipMergeLabel(cx *core.Scope, method string) string {
	switch method {
	case protocol.MergeMethodMerge:
		return locales.ShipMerge(cx)
	case protocol.MergeMethodRebase:
		return locales.GitMergeRebase(cx)
	}
	return locales.GitMergeSquash(cx)
}

// shipMethodLabel is a merge method's short name in the confirmation layer and the menu.
func shipMethodLabel(cx *core.Scope, method string) string {
	switch method {
	case protocol.MergeMethodMerge:
		return locales.ShipMethodMerge(cx)
	case protocol.MergeMethodRebase:
		return locales.ShipMethodRebase(cx)
	}
	return locales.ShipMethodSquash(cx)
}

// ShipPrimaryLabel is the text of the Ship button of the selected workspace (tracked): its next delivery step, which the command center's Ship row shows.
func ShipPrimaryLabel(cx *core.Scope, app *state.AppState) string {
	primary, _ := app.Ship.Action()
	return shipStepLabel(cx, app, primary, changeRequestAbbrev(app))
}

// shipStepLabel is a step's text: the next thing to do.
func shipStepLabel(cx *core.Scope, app *state.AppState, step state.ShipStep, cr string) string {
	switch step.Kind {
	case state.ShipApprove:
		return locales.ShipApprove(cx)
	case state.ShipAnswer:
		return locales.ShipAnswer(cx)
	case state.ShipStop:
		return locales.ShipStop(cx)
	case state.ShipResolve:
		return locales.ShipResolve(cx)
	case state.ShipRebase:
		upstream := ""
		if st := app.CheckoutStatus.Get(); st != nil {
			upstream = st.Upstream
		}
		return locales.ShipRebase(cx, upstream)
	case state.ShipPull:
		return pullLabel(cx, app)
	case state.ShipReview:
		return locales.ShipReview(cx)
	case state.ShipCommitPushPR:
		return locales.ShipCommitPushPR(cx, cr)
	case state.ShipCommitPush:
		return locales.ShipCommitPush(cx)
	case state.ShipCommit:
		return locales.DiffCommit(cx)
	case state.ShipCommitDialog:
		return locales.ShipCommitDialog(cx)
	case state.ShipPush:
		return locales.GitPush(cx)
	case state.ShipPushPR:
		return locales.ShipPushPR(cx, cr)
	case state.ShipPublish:
		return locales.ShipPublish(cx)
	case state.ShipCreatePR:
		return locales.ShipCreatePR(cx, cr)
	case state.ShipCreatePRForm:
		return locales.ShipCreatePRForm(cx, cr)
	case state.ShipFixChecks:
		return locales.ShipFixChecks(cx)
	case state.ShipMerge:
		return shipMergeLabel(cx, app.MergeMethod.Get())
	case state.ShipArchive:
		return locales.ShipArchive(cx)
	case state.ShipMergeMethod:
		return locales.ShipMergeMethod(cx)
	case state.ShipRenameBranch:
		return locales.GitRenameBranch(cx)
	case state.ShipStash:
		return locales.ShipStash(cx)
	case state.ShipForcePush:
		return locales.ShipForcePush(cx)
	}
	return locales.GitPush(cx)
}

// shipStepIcon is a step's glyph.
func shipStepIcon(kind state.ShipStepKind) func() *core.SVG {
	switch kind {
	case state.ShipApprove, state.ShipAnswer:
		return lucide.ShieldCheck
	case state.ShipStop:
		return lucide.Square
	case state.ShipResolve, state.ShipFixChecks:
		return lucide.Bot
	case state.ShipRebase:
		return lucide.GitBranch
	case state.ShipPull:
		return lucide.ArrowDown
	case state.ShipReview:
		return lucide.FileDiff
	case state.ShipCommit, state.ShipCommitDialog:
		return lucide.GitCommitHorizontal
	case state.ShipCommitPushPR, state.ShipPushPR, state.ShipCreatePR, state.ShipCreatePRForm:
		return lucide.GitPullRequest
	case state.ShipMerge:
		return lucide.GitMerge
	case state.ShipArchive:
		return lucide.Archive
	case state.ShipStash:
		return lucide.Archive
	}
	return lucide.ArrowUp
}

// shipFailedStep names a failed step without the ellipsis of the dialog that started it, "Commit failed", not "Commit… failed", and without the number of commits to pull.
func shipFailedStep(cx *core.Scope, app *state.AppState, kind state.ShipStepKind, cr string) string {
	switch kind {
	case state.ShipPull:
		return locales.GitPull(cx)
	case state.ShipCommitDialog:
		kind = state.ShipCommit
	case state.ShipCreatePRForm:
		kind = state.ShipCreatePR
	}
	return shipStepLabel(cx, app, state.ShipStep{Kind: kind}, cr)
}

// shipProgressLabel names the git step a run is at.
func shipProgressLabel(cx *core.Scope, r state.ShipRun, app *state.AppState, cr string) string {
	switch r.Stage {
	case state.ShipStageCommit:
		return locales.ShipStageCommit(cx)
	case state.ShipStagePush:
		return locales.ShipStagePush(cx)
	case state.ShipStagePR:
		return locales.ShipStagePR(cx, cr)
	case state.ShipStageMerge:
		return locales.ShipStageMerge(cx)
	case state.ShipStagePull:
		return locales.ShipStagePull(cx)
	case state.ShipStageRebase:
		return locales.ShipStageRebase(cx)
	case state.ShipStageStash:
		return locales.ShipStageStash(cx)
	}
	return shipStepLabel(cx, app, state.ShipStep{Kind: r.Kind}, cr)
}

// shipResultText is a finished run's result: the change request it opened or merged, the commits it pushed, or what it did.
func shipResultText(cx *core.Scope, r state.ShipRun) string {
	res := r.Result
	switch {
	case res.PR != nil:
		return changeRequestRef(res.PR.Forge, res.PR.Number) + " ↗"
	case res.Merged != nil:
		return locales.ShipResultMerged(cx, changeRequestRef(res.Merged.Forge, res.Merged.Number))
	}
	switch res.Stage {
	case state.ShipStagePush:
		if res.Pushed > 0 {
			return locales.ShipResultPushed(cx, strconv.Itoa(res.Pushed))
		}
		return locales.ShipResultPushedBranch(cx)
	case state.ShipStageCommit:
		return locales.ShipResultCommitted(cx)
	case state.ShipStagePull:
		return locales.ShipResultPulled(cx)
	case state.ShipStageRebase:
		return locales.ShipResultRebased(cx)
	case state.ShipStageStash:
		return locales.ShipResultStashed(cx)
	}
	return ""
}

// shipStatusText sits beside the button: a failed run's readable error, a finished run's result (a change request opens in the browser), or why the step cannot run.
func shipStatusText(cx *core.Scope, app *state.AppState, view *core.Memo[shipActionView], colors ui.Colors) core.Node {
	text := func(id string, content func() string, color func() core.Color) core.Node {
		return core.Text{
			TestID:      id,
			ContentFunc: content,
			MaxLines:    1,
			Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pt(180)},
			StyleFunc:   func() core.Style { return core.Style{Color: color()} },
		}
	}
	failedText := func(cx *core.Scope) core.Node {
		return text("ship-error", func() string {
			if err := app.Ship.Current().Err; err != nil {
				return describeErr(cx, err)
			}
			return ""
		}, func() core.Color { return theme.StatusDanger(cx.Dark()) })
	}
	resultLink := func(cx *core.Scope) core.Node {
		ok := func() core.Color { return theme.StatusSuccess(cx.Dark()) }
		return motion.Button{
			TestID:    "ship-result",
			LabelFunc: func() string { return shipResultText(cx, app.Ship.Current()) },
			OnPress: func(core.PressEvent) {
				if pr := app.Ship.Current().Result.PR; pr != nil && pr.URL != "" {
					cx.OpenURL(pr.URL, nil)
				}
			},
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)},
			Children: []core.Node{
				theme.Icon(lucide.Check, 13, ok),
				text("ship-result-text", func() string { return shipResultText(cx, app.Ship.Current()) }, ok),
			},
		}
	}
	reason := func(cx *core.Scope) core.Node {
		return core.Show{
			When: func() bool { return !app.Ship.Running() && view.Get().primary.ReasonText(locales.For(cx)) != "" },
			Then: func(cx *core.Scope) core.Node {
				return text("ship-reason", func() string { return view.Get().primary.ReasonText(locales.For(cx)) }, colors.Muted)
			},
		}
	}
	return core.Show{
		When: func() bool { return app.Ship.Current().Phase == state.ShipFailed },
		Then: failedText,
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { r := app.Ship.Current(); return r.Phase == state.ShipDone && shipResultText(cx, r) != "" },
				Then: resultLink,
				Else: reason,
			}
		},
	}
}

// shipMenu is the ▾ beside the button: the fixed steps, each with the reason it cannot run, the merge method Merge remembers, and a failed run's full output.
func shipMenu(cx *core.Scope, app *state.AppState, view *core.Memo[shipActionView], press func(state.ShipStep), outputOpen *core.Signal[bool], cr func() string) motion.Menu {
	colors := ui.ColorsOf(cx)
	step := func(kind state.ShipStepKind) state.ShipStep {
		for _, s := range view.Get().menu {
			if s.Kind == kind {
				return s
			}
		}
		return state.ShipStep{Kind: kind, DisabledReason: state.ShipBlockUnread}
	}
	item := func(kind state.ShipStepKind, testID string) core.Node {
		return motion.MenuItem{
			TestID:   testID,
			Icon:     shipStepIcon(kind),
			TextFunc: func() string { return shipStepLabel(cx, app, state.ShipStep{Kind: kind}, cr()) },
			Trailing: core.Text{
				ContentFunc: func() string { return step(kind).ReasonText(locales.For(cx)) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 11, Margin: core.Edges{Left: 12}},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
			},
			Disabled: func() bool { return app.Ship.Running() || step(kind).Disabled() },
			OnSelect: func() { press(step(kind)) },
		}
	}
	methodItem := func(m string) core.Node {
		return motion.MenuItem{
			TestID:   "ship-menu-method-" + m,
			TextFunc: func() string { return shipMethodLabel(cx, m) },
			Checked:  func() bool { return app.MergeMethod.Get() == m },
			OnSelect: func() { _ = app.MergeMethod.Set(m) },
		}
	}
	return motion.Menu{
		TestID:    "ship-menu",
		LabelFunc: func() string { return locales.ShipMore(cx) },
		Align:     core.AlignEnd,
		Trigger:   ui.Button{Icon: lucide.ChevronDown, Variant: ui.ButtonOutline, Size: ui.SizeSmall},
		OnOpenChange: func(open bool, _ base.Reason) {
			if open {
				app.Ship.FetchUpstream()
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return view.Get().menu[0].Kind == state.ShipRebase },
				Then: func(cx *core.Scope) core.Node { return item(state.ShipRebase, "ship-menu-rebase") },
			},
			item(state.ShipCommitDialog, "ship-menu-commit"),
			item(state.ShipPush, "ship-menu-push"),
			item(state.ShipCreatePRForm, "ship-menu-create-pr"),
			ui.MenuSeparator{},
			ui.MenuLabel{Text: locales.ShipMergeMethod(cx)},
			methodItem(protocol.MergeMethodSquash),
			methodItem(protocol.MergeMethodMerge),
			methodItem(protocol.MergeMethodRebase),
			ui.MenuSeparator{},
			item(state.ShipRenameBranch, "ship-menu-rename"),
			item(state.ShipStash, "ship-menu-stash"),
			item(state.ShipForcePush, "ship-menu-force-push"),
			core.Show{
				When: func() bool { return app.Ship.Current().Phase == state.ShipFailed },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						ui.MenuSeparator{},
						motion.MenuItem{
							TestID:   "ship-menu-output",
							Icon:     lucide.ScrollText,
							TextFunc: func() string { return locales.ShipShowOutput(cx) },
							OnSelect: func() { outputOpen.Set(true) },
						},
					}
				},
			},
		},
	}
}

func toolbarShipMenu(cx *core.Scope, menu motion.Menu, synced func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	label := func() string {
		if synced() {
			return locales.ShipBlockUpToDate(cx) + " · " + locales.ShipMore(cx)
		}
		return locales.ShipMore(cx)
	}
	menu.LabelFunc = label
	open := core.NewSignal(cx, false)
	menu.Open = open.Get
	opened := menu.OnOpenChange
	menu.OnOpenChange = func(v bool, reason base.Reason) {
		open.Set(v)
		opened(v, reason)
	}
	icon := func() *core.SVG {
		if synced() {
			return lucide.CircleCheck()
		}
		return lucide.ChevronDown()
	}
	tint := func() core.Color {
		if synced() {
			return theme.StatusSuccess(cx.Dark())
		}
		return colors.Muted()
	}
	menu.Face = shellkit.IconTip(cx, "ship-menu-tip", label, open.Get, motion.MenuFace{
		Style:    core.Style{Width: core.Pt(28), Height: core.Pt(28), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
		Children: []core.Node{theme.Icon(icon, 16, tint)},
	})
	return menu
}

// shipConfirmTarget is what a confirmed step acts on: the change request and the branch it merges into, or the branch and where it goes.
func shipConfirmTarget(app *state.AppState, step state.ShipStep) string {
	st := app.CheckoutStatus.Get()
	if st == nil {
		return ""
	}
	switch step.Kind {
	case state.ShipMerge:
		if pr := st.PullRequest; pr != nil {
			base := pr.BaseBranch
			if base == "" {
				base = st.BaseBranch
			}
			return changeRequestRef(pr.Forge, pr.Number) + " → " + base
		}
	case state.ShipCommit:
		return st.Branch
	case state.ShipPublish:
		return st.Branch + " → origin"
	}
	if st.Upstream != "" {
		return st.Branch + " → " + st.Upstream
	}
	return st.Branch + " → origin/" + st.Branch
}

// The layer is a core.Overlay anchored on the primary button rather than a ui.Popover, because a Popover's trigger ignores its OnPress and Disabled (nsgo ui/popover.go:19) and the button must stay disabled with a reason and run directly when no confirmation is needed.
// shipConfirmLayer asks before a step that publishes to the default branch, merges, or rewrites the remote: it names the target and, for a merge, the method Tab steps through. Enter confirms and Escape cancels.
func shipConfirmLayer(cx *core.Scope, app *state.AppState, anchor *core.Ref, confirming *core.Signal[*state.ShipStep], method *core.Signal[string], confirm func(), cr func() string) core.Node {
	colors := ui.ColorsOf(cx)
	step := func() state.ShipStep {
		if s := confirming.Get(); s != nil {
			return *s
		}
		return state.ShipStep{}
	}
	isMerge := func() bool { return step().Kind == state.ShipMerge }
	label := func() string {
		if isMerge() {
			return shipMergeLabel(cx, method.Get())
		}
		return shipStepLabel(cx, app, step(), cr())
	}
	cancel := func() { confirming.Set(nil) }
	keys := core.KeyOptions{When: core.KeyNotEditing}
	cx.OnKeyWith("enter", keys, confirm)
	nextMethod := func() {
		cur := method.GetUntracked()
		for i, m := range shipMergeMethods {
			if m == cur {
				method.Set(shipMergeMethods[(i+1)%len(shipMergeMethods)])
				return
			}
		}
		method.Set(shipMergeMethods[0])
	}
	methodButton := func(m string) core.Node {
		return motion.ToggleButton{
			TestID:   "ship-confirm-method-" + m,
			Text:     shipMethodLabel(cx, m),
			On:       func() bool { return method.Get() == m },
			OnChange: func(bool) { method.Set(m) },
		}
	}
	return core.Overlay{
		Anchor:         anchor,
		AnchorContent:  true,
		Placement:      core.PlaceBottom,
		Align:          core.AlignStart,
		Offset:         6,
		Margin:         8,
		OnCancel:       cancel,
		OnPressOutside: func(core.Point) { cancel() },
		StyleFunc: func() core.Style {
			return ui.FinOf(cx).Menu().Over(core.Style{Padding: core.All(12), Gap: 10, MinWidth: core.Pt(280), MaxWidth: core.Pt(400), CornerRadius: ui.RadiusCard, BorderWidth: 1, Color: colors.Text()})
		},
		Children: []core.Node{
			core.View{
				TestID: "ship-confirm",
				Role:   core.RoleDialog,
				Style:  core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 3},
						Children: []core.Node{
							theme.Textf(label, 13, ui.Semibold, colors.Text),
							core.Text{
								TestID:      "ship-confirm-target",
								ContentFunc: func() string { return shipConfirmTarget(app, step()) },
								Style:       core.Style{FontFamily: ui.Mono, FontSize: 12},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
							core.Show{
								When: func() bool { return step().Kind == state.ShipForcePush },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{Content: "--force-with-lease", Style: core.Style{FontFamily: ui.Mono, FontSize: 11}, StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} }}
								},
							},
						},
					},
					core.Show{
						When: isMerge,
						Then: func(cx *core.Scope) core.Node {
							// Tab steps the merge method only while there is one to pick; other confirmations keep Tab for moving the focus.
							cx.OnKeyWith("tab", keys, nextMethod)
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									ui.ToggleGroup{
										TestID:   "ship-confirm-method",
										Label:    locales.ShipMergeMethod(cx),
										Children: []core.Node{methodButton(protocol.MergeMethodSquash), methodButton(protocol.MergeMethodMerge), methodButton(protocol.MergeMethodRebase)},
									},
									theme.Text(cx.KeyLabel("tab"), 11, ui.Regular, colors.Faint),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6},
						Children: []core.Node{
							motion.Action{TestID: "ship-confirm-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: cancel},
							motion.Action{TestID: "ship-confirm-run", TextFunc: label, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, AutoFocus: true, OnPress: confirm},
						},
					},
				},
			},
		},
	}
}

// shipOutputDialog shows a failed run's full output, which the button sums up in one line.
func shipOutputDialog(cx *core.Scope, app *state.AppState, open *core.Signal[bool]) core.Node {
	return motion.Dialog{
		TestID:    "ship-output-dialog",
		Open:      open.Get,
		TitleFunc: func() string { return locales.ShipOutputTitle(cx) },
		OnOpenChange: func(o bool, _ base.Reason) {
			if !o {
				open.Set(false)
			}
		},
		Style: core.Style{Width: core.Pt(640), MaxWidth: core.Pct(100)},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(420)},
				Children: []core.Node{
					core.Text{TestID: "ship-output", ContentFunc: func() string { return app.Ship.Current().Output }, Selectable: core.SelectableOn, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{TextFunc: func() string { return locales.ActionClose(cx) }, Variant: ui.ButtonGhost, OnPress: func() { open.Set(false) }},
		},
	}
}

// shipTarget is what a delivery step works on: the checkout and its status when the user pressed. A step that asks first keeps them until the answer, so that it never runs on another repository or merges another change request than the one it asked about.
type shipTarget struct {
	ws protocol.Workspace
	st *protocol.CheckoutStatus
}

func shipTargetNow(cx *core.Scope, app *state.AppState) shipTarget {
	in := shipTarget{st: app.CheckoutStatus.GetUntracked()}
	if ws := core.Untracked(cx, app.GitWorkspace); ws != nil {
		in.ws = *ws
	}
	return in
}

// runShipStep runs a step in a checkout: git steps through app.Ship.RunIn, which shows their progress and result on the button, and the others by opening where the user acts.
func runShipStep(cx *core.Scope, app *state.AppState, in shipTarget, step state.ShipStep, method string) {
	st := in.st
	switch step.Kind {
	case state.ShipApprove, state.ShipAnswer:
		// The cards are most urgent first, so the session's first is the one the step names.
		id := app.SelectedSessionID.GetUntracked()
		for _, c := range app.Slot.Cards.GetUntracked() {
			if c.Session.ID == id {
				app.Slot.Show(c.Key)
				break
			}
		}
		app.Shell.FocusAttentionSlot.Set(true)
	case state.ShipStop:
		app.StopActiveSession()
	case state.ShipResolve:
		// The recovery card's conflict when it has one, else the merge, rebase or cherry-pick the checkout is stopped in without conflicted files left.
		f := core.Untracked(cx, app.GitRecovery.Active)
		if (f == nil || f.Kind != state.GitRecoveryConflict) && st != nil {
			f = &state.GitFailure{Kind: state.GitRecoveryConflict, WorkspaceID: in.ws.ID, Cwd: st.Cwd, Branch: st.Branch, Operation: st.Operation, ConflictFiles: st.ConflictFiles, Paused: true}
		}
		if f != nil {
			app.UpdateComposerDraft(state.BuildGitRecoveryPrompt(*f, ""))
			app.ActivePane.Set(state.PaneChat)
		}
	case state.ShipRebase:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipPullOp(true))
	case state.ShipPull:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipPullOp(false))
	case state.ShipReview:
		app.DiffReview.OpenTurn("")
	case state.ShipCommitPushPR:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipDeliverOp(true, true, true, app.SelectedSessionID.GetUntracked()))
	case state.ShipCommitPush:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipDeliverOp(true, true, false, ""))
	case state.ShipCommit:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipDeliverOp(true, false, false, ""))
	case state.ShipCommitDialog:
		app.Ship.CommitOpen.Set(true)
	case state.ShipPush, state.ShipPublish:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipDeliverOp(false, true, false, ""))
	case state.ShipPushPR:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipDeliverOp(false, true, true, app.SelectedSessionID.GetUntracked()))
	case state.ShipCreatePR:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipDeliverOp(false, false, true, app.SelectedSessionID.GetUntracked()))
	case state.ShipCreatePRForm:
		app.ActivePane.Set(state.PaneGit)
		app.Ship.PRFormOpen.Set(true)
	case state.ShipFixChecks:
		if st != nil && st.PullRequest != nil {
			app.ActivePane.Set(state.PaneChat)
			app.SendRawPrompt(app.InRepository(failedChecksPrompt(*st.PullRequest)))
		}
	case state.ShipMerge:
		if st != nil && st.PullRequest != nil {
			app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipMergeOp(*st.PullRequest, method))
		}
	case state.ShipArchive:
		if ws := core.Untracked(cx, app.SelectedWorkspace); ws != nil {
			app.Shell.ConfirmArchiveWorkspace(*ws, true)
		}
	case state.ShipRenameBranch:
		app.ActivePane.Set(state.PaneGit)
		app.Ship.RenameOpen.Set(true)
	case state.ShipStash:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipStashOp)
	case state.ShipForcePush:
		app.Ship.RunIn(in.ws, step.Kind, shipTimeout, shipForcePushOp)
	}
}
