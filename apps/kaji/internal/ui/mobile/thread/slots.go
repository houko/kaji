package thread

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// stopped is an order that broke off, with what brings it on. Its session's own error stands in the transcript.
func (t *phoneThread) stopped(cx *core.Scope) core.Node {
	app := t.App
	mission := func() protocol.BotItem {
		if studio := app.Shell.Studio.Get(); studio != nil {
			id := threadRow(app).Mission.ID
			for _, it := range studio.Items() {
				if id != "" && it.ID == id {
					return it
				}
			}
		}
		return protocol.BotItem{}
	}
	return core.Show{When: func() bool {
		m := mission().Studio
		return m != nil && (m.Phase == "stopped" || m.Phase == "queue-error")
	}, Then: func(cx *core.Scope) core.Node {
		studio := app.Shell.Studio.GetUntracked()
		return phone.FailedCard{TestID: "thread-order-stopped", Reason: func() string { return reviewdata.NonEmpty(mission().WaitReason, mission().Title) }, Action: phone.Button{TestID: "thread-order-resume", Text: func() string { return locales.BotsResume(cx) }, Busy: studio.Busy.Get, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
			studio.Control(core.Untracked(cx, mission), "resume", "")
		}}}
	}}
}

// slotCards are what else stopped the work and waits for a word from the user: a limit, a failed git operation, a move to another computer. The requests to run, change or answer something are phone.Requests'.
func (t *phoneThread) slotCards(cx *core.Scope) core.Node {
	app := t.App
	cards := core.NewMemoFunc(cx, func() []state.SlotCard {
		var out []state.SlotCard
		for _, c := range app.Slot.Cards.Get() {
			if c.Kind != state.SlotPermission && c.Kind != state.SlotQuestion {
				out = append(out, c)
			}
		}
		return out
	}, nil)
	return core.EachFunc(cards.Get, func(c state.SlotCard) string { return c.Key }, equalSlotCard, func(cx *core.Scope, card func() state.SlotCard, _ func() int) core.Node {
		c := core.Untracked(cx, card)
		switch c.Kind {
		case state.SlotTurnLimit:
			return phoneTurnLimit(cx, app, c.Session.ID)
		case state.SlotGitRecovery:
			return phoneGitRecovery(cx, app)
		case state.SlotUsageLimit:
			return phoneUsageLimit(cx, app, c.Session.ID)
		case state.SlotCompactHandoff:
			return stopCard{TestID: "compact-handoff-card", Icon: lucide.FoldVertical, Title: func() string { return locales.CompactUnsupportedTitle(cx) }, Text: func() string { return locales.CompactUnsupportedMessage(cx) }, Buttons: []phone.Button{
				{TestID: "compact-handoff-cancel", Text: func() string { return locales.ActionCancel(cx) }, OnPress: func() { app.Compaction.HandoffOffer.Set("") }},
				{TestID: "compact-handoff-confirm", Kind: phone.Primary, Text: func() string { return locales.CompactStartFresh(cx) }, OnPress: func() {
					app.Compaction.HandoffOffer.Set("")
					app.StartFreshWithHandoff(c.Session.ID)
				}},
			}}
		case state.SlotMoveProposal:
			proposal := func() protocol.SessionMoveProposal {
				if a := app.Session(c.Session.ID); a != nil && a.MoveProposal != nil {
					return *a.MoveProposal
				}
				return protocol.SessionMoveProposal{}
			}
			return stopCard{TestID: "session-move-proposal", Icon: lucide.ArrowRightLeft, Title: func() string {
				if p := proposal(); p.Mode == protocol.SessionMoveModeCopy {
					return locales.SessionMoveProposalCopy(cx, p.HostName)
				}
				return locales.SessionMoveProposalMove(cx, proposal().HostName)
			}, Text: func() string { return proposal().Reason }, Buttons: []phone.Button{
				{TestID: "session-move-proposal-dismiss", Text: func() string { return locales.SessionMoveProposalDismiss(cx) }, OnPress: func() { app.SessionMove.DismissProposal(c.Session.ID) }},
				{TestID: "session-move-proposal-review", Kind: phone.Primary, Text: func() string { return locales.SessionMoveProposalReview(cx) }, OnPress: func() { app.SessionMove.Review(c.Session.ID, core.Untracked(cx, proposal)) }},
			}}
		case state.SlotRuleProposal:
			return phoneRuleProposal(cx, app, c.Session.ID, strings.TrimPrefix(c.Key, "rule:"))
		case state.SlotMoved:
			moved := func() (server, id, host string, ok bool) {
				if a := app.Session(c.Session.ID); a != nil {
					return protocol.SessionMovedTo(*a)
				}
				return "", "", "", false
			}
			host := func() string { _, _, h, _ := moved(); return h }
			return stopCard{TestID: "session-moved-banner", Icon: lucide.ArrowRightLeft, Title: func() string { return locales.SessionMovedBanner(cx, host()) }, Buttons: []phone.Button{
				{TestID: "session-moved-open", Kind: phone.Primary, Text: func() string { return locales.SessionMoveOpen(cx, host()) }, OnPress: func() {
					if server, id, _, ok := moved(); ok {
						app.SessionMove.OpenMovedSession(server, id)
					}
				}},
			}}
		}
		return core.Group{}
	})
}

// stopCard says why the work stopped and what the user can do about it.
type stopCard struct {
	TestID      string
	Icon        phone.Icon
	Tint        func() core.Color
	Title, Text func() string
	// Body stands between the text and the buttons.
	Body    core.Node
	Buttons []phone.Button
}

func (s stopCard) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	tint := s.Tint
	if tint == nil {
		tint = colors.Waiting
	}
	kids := []core.Node{core.View{Style: core.Style{Direction: core.Row, Gap: 10}, Children: []core.Node{
		core.View{Style: core.Style{Height: core.Pt(22), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(s.Icon, 19, tint)}},
		phone.Label(s.Title, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}).Merge(phone.Grow), colors.Text, 0),
	}}}
	if s.Text != nil {
		kids = append(kids, core.Show{When: func() bool { return strings.TrimSpace(s.Text()) != "" }, Then: func(*core.Scope) core.Node { return phone.Label(s.Text, phone.TypeBody, colors.Muted, 0) }})
	}
	if s.Body != nil {
		kids = append(kids, s.Body)
	}
	if len(s.Buttons) > 0 {
		row := make([]core.Node, len(s.Buttons))
		for i, b := range s.Buttons {
			row[i] = b
		}
		kids = append(kids, phone.Halves(cx, row...))
	}
	return core.View{TestID: s.TestID, Style: core.Style{Padding: core.All(14), Gap: 12}.Merge(phone.Rounded(phone.RadiusDeck)), StyleFunc: theme.Filled(colors.Surface), Children: kids}
}

// phoneRuleProposal is a rule that a session offers for the project's later sessions, to review or to decline.
func phoneRuleProposal(cx *core.Scope, app *state.AppState, sessionID, proposalID string) core.Node {
	reviewing := core.NewSignal(cx, false)
	proposal := workspace.RuleProposal(app, sessionID, proposalID)
	resolve := func() { app.ResolveRuleProposal(sessionID, proposalID) }
	off := func() bool { return !phone.Online(app) }
	return core.Group{
		stopCard{TestID: "rule-proposal", Icon: lucide.BookOpen, Tint: phone.ColorsOf(cx).Accent, Title: reviewdata.Saying(cx, locales.RuleProposalTitle), Text: func() string {
			p := proposal()
			return strings.TrimSpace(p.Text + "\n\n" + p.Reason)
		}, Buttons: []phone.Button{
			{TestID: "rule-proposal-decline", Disabled: off, Text: reviewdata.Saying(cx, locales.RuleProposalDecline), OnPress: resolve},
			{TestID: "rule-proposal-review", Kind: phone.Primary, Disabled: off, Text: reviewdata.Saying(cx, locales.TaskRuleReview), OnPress: func() { reviewing.Set(true) }},
		}},
		workspace.RuleProposalReview(app, sessionID, proposal, reviewing, resolve),
	}
}

// phoneTurnLimit is a turn a limit stopped: go on once, or with a higher limit.
func phoneTurnLimit(cx *core.Scope, app *state.AppState, id string) core.Node {
	var lim protocol.TurnLimit
	if a := core.Untracked(cx, func() *protocol.SessionSnapshot { return app.Session(id) }); a != nil && a.Limits != nil && a.Limits.Stop != nil {
		lim = *a.Limits.Stop
	}
	current := func() *protocol.SessionSnapshot {
		if a := app.Session(id); a != nil && a.Limits != nil && a.Limits.Stop != nil && a.Limits.Stop.StopID == lim.StopID {
			return a
		}
		return nil
	}
	higher := core.NewSignal(cx, strconv.FormatFloat(workspace.SuggestedLimit(lim), 'f', -1, 64))
	raising := core.NewSignal(cx, false)
	value := func() (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(higher.Get()), 64)
		return v, err == nil && v > lim.Limit && (lim.Measure != protocol.LimitMeasureMinutes || v <= protocol.MaxTurnMaxMinutes)
	}
	raise := func() {
		var v float64
		var ok bool
		cx.Untrack(func() { v, ok = value() })
		if a := core.Untracked(cx, current); a != nil && ok {
			raising.Set(false)
			app.SetSessionLimits(workspace.RaiseLimitRequest(*a, lim, v))
		}
	}
	off := func() bool { return !phone.Online(app) }
	return core.Group{
		stopCard{TestID: "turn-limit-card", Icon: workspace.TurnLimitIcon(lim), Title: func() string { return workspace.TurnLimitText(cx, lim) }, Buttons: []phone.Button{
			{TestID: "turn-limit-raise", Disabled: off, Text: reviewdata.Saying(cx, locales.TurnLimitRaise), OnPress: func() { raising.Set(true) }},
			{TestID: "turn-limit-continue", Kind: phone.Primary, Disabled: off, Text: reviewdata.Saying(cx, locales.TurnLimitContinueOnce), OnPress: func() {
				if a := core.Untracked(cx, current); a != nil {
					app.SetSessionLimits(protocol.SessionLimitsSetRequest{SessionID: a.ID, StopID: lim.StopID, ContinueOnce: true})
				}
			}},
		}},
		phone.Sheet{TestID: "turn-limit-raise-sheet", Open: raising.Get, OnClose: func() { raising.Set(false) }, Title: reviewdata.Saying(cx, locales.TurnLimitNewLimit), Children: []core.Node{phone.Pad(10,
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
				phone.Field{TestID: "turn-limit-raise-input", Value: higher.Get, OnChange: higher.Set, Placeholder: reviewdata.Saying(cx, locales.TurnLimitNewLimit), OnSubmit: raise},
				phone.Label(func() string { return workspace.LimitUnit(cx, lim) }, phone.TypeBody.Merge(core.Style{FlexShrink: core.NoShrink}), phone.ColorsOf(cx).Muted, 1),
			}},
			phone.Button{TestID: "turn-limit-raise-save", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.TurnLimitRaise), Disabled: func() bool { _, ok := value(); return !ok || off() }, OnPress: raise},
		)}},
	}
}

// phoneUsageLimit is an account that ran out: wait for its reset, or go on now.
func phoneUsageLimit(cx *core.Scope, app *state.AppState, id string) core.Node {
	limit := func() protocol.SessionUsageLimit {
		if a := app.Session(id); a != nil && a.UsageLimit != nil {
			return *a.UsageLimit
		}
		return protocol.SessionUsageLimit{}
	}
	act := func(auto *bool, now bool) {
		if l := core.Untracked(cx, limit); l.RunID != "" {
			app.SetSessionUsageLimit(id, l.RunID, auto, now)
		}
	}
	return stopCard{TestID: "usage-limit-card", Icon: lucide.Hourglass, Title: func() string { return locales.UsageLimitBannerTitle(cx) }, Text: func() string {
		var lines []string
		if l := limit(); l.ResetAt != nil {
			at := workspace.UsageResetClock(cx, *l.ResetAt, cx.WallTime())
			if l.AutoResume {
				lines = append(lines, locales.UsageLimitContinuesAt(cx, at))
			} else {
				lines = append(lines, locales.UsageLimitResetsAt(cx, at))
			}
		}
		if a := app.Session(id); a != nil && a.LastError != "" {
			lines = append(lines, a.LastError)
		}
		return strings.Join(lines, "\n")
	}, Body: core.Show{When: func() bool { l := limit(); return l.ResetAt != nil }, Then: func(cx *core.Scope) core.Node {
		label := func() string { return locales.UsageLimitResumeAtReset(cx) }
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(phone.Target)}, Children: []core.Node{
			phone.Label(label, phone.TypeLabel.Merge(phone.Grow), phone.ColorsOf(cx).Text, 2),
			phone.Switch{TestID: "usage-limit-resume-at-reset", Label: label, Checked: func() bool { return limit().AutoResume }, Disabled: func() bool { return !phone.Online(app) }, OnChange: func(on bool) { act(&on, false) }},
		}}
	}}, Buttons: []phone.Button{{TestID: "usage-limit-resume-now", Text: func() string { return locales.UsageLimitResumeNow(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { act(nil, true) }}}}
}

// phoneGitRecovery is a commit, a push or a merge that git refused, which a session can put right.
func phoneGitRecovery(cx *core.Scope, app *state.AppState) core.Node {
	rec := app.GitRecovery
	failure := func() state.GitFailure {
		if f := rec.Active(); f != nil {
			return *f
		}
		return state.GitFailure{}
	}
	picking := core.NewSignal(cx, false)
	target := func() string {
		for _, a := range rec.TargetSessions() {
			if a.ID == rec.EffectiveTarget() {
				return reviewdata.NonEmpty(a.Title, a.Provider)
			}
		}
		return locales.SessionNew(cx)
	}
	details := func() string {
		if f := failure(); f.Output != "" {
			return strings.TrimSpace(f.Output)
		}
		return strings.Join(failure().ConflictFiles, "\n")
	}
	buttons := []phone.Button{{TestID: "git-recovery-send", Kind: phone.Primary, Icon: lucide.Wrench, Text: func() string { return locales.PhThreadFix(cx) }, Busy: rec.Busy, Disabled: func() bool { return !rec.CanSend() || !phone.Online(app) }, OnPress: rec.Send}}
	if f := core.Untracked(cx, failure); !f.Paused {
		buttons = append([]phone.Button{{TestID: "git-recovery-dismiss", Text: func() string { return locales.ActionClose(cx) }, OnPress: rec.Dismiss}}, buttons...)
	}
	return core.Group{
		stopCard{TestID: "git-recovery-card", Icon: lucide.CircleAlert, Tint: phone.ColorsOf(cx).Danger, Title: func() string { f := failure(); return workspace.GitRecoveryTitle(cx, &f) }, Body: core.Group{
			core.Show{When: func() bool { return details() != "" }, Then: func(cx *core.Scope) core.Node { return phone.MonoBox(cx, "git-recovery-details", details) }},
			phone.Field{TestID: "git-recovery-instruction", Value: rec.Instruction.Get, OnChange: rec.Instruction.Set, Placeholder: func() string { return locales.GitRecoveryInstruction(cx) }, Multiline: true},
			phone.Picker(cx, "git-recovery-target", lucide.Bot, target, core.Style{}, func() { picking.Set(true) }),
		}, Buttons: buttons},
		phone.Sheet{TestID: "git-recovery-targets", Open: picking.Get, OnClose: func() { picking.Set(false) }, Title: func() string { return locales.GitRecoveryTarget(cx) }, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			pick := func(id string, text func() string) core.Node {
				return phone.ActionRow{TestID: "git-recovery-target-" + id, Text: text, Checked: func() bool { return rec.EffectiveTarget() == id }, OnPress: func() { rec.Target.Set(id); picking.Set(false) }}
			}
			var rows []core.Node
			for _, a := range rec.TargetSessions() {
				rows = append(rows, pick(a.ID, func() string { return reviewdata.NonEmpty(a.Title, a.Provider) }))
			}
			return phone.Actions(cx, append(rows, pick(state.GitRecoveryNewSession, func() string { return locales.SessionNew(cx) }))...)
		})}},
	}
}
