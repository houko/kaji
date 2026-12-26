package workspace

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AttentionSlot is the one place above the composer where the selected workspace waits on the user (state.AttentionSlotState): a card at a time, naming the session that asks, with a stepper through the others. It takes the keyboard focus when AppState.OpenAttention or attention.focus asks for it, and while it has the focus its keys decide the card (state.ScopeSlot). Once the last card goes it offers the next workspace that needs the user.
func AttentionSlot(cx *core.Scope, app *state.AppState) core.Node {
	slot := app.Slot
	colors := ui.ColorsOf(cx)
	ref := &core.Ref{}
	focused := core.NewSignal(cx, false)
	// Open trails the cards by a step, so a card shows at once and the slot stays while its last card makes way for the offer.
	shown := func() bool { return len(slot.Cards.Get()) > 0 || slot.Open.Get() }
	// The slot takes the focus it was asked for once it shows; with nothing to show the request lapses.
	cx.Effect(func() {
		if !app.Shell.FocusAttentionSlot.Get() {
			return
		}
		show := shown()
		cx.Untrack(func() {
			app.Shell.FocusAttentionSlot.Set(false)
			if show {
				cx.Post(ref.Focus)
			}
		})
	})
	current := core.NewMemo(cx, func() string {
		if c, _, ok := slot.Current(); ok {
			return c.Key
		}
		return ""
	})
	tone := func() core.Color {
		c, _, ok := slot.Current()
		if !ok {
			return colors.Border()
		}
		return slotCardTone(cx, c.Kind)
	}
	return core.Show{
		When: shown,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID:    "attention-slot",
				Ref:       ref,
				Focusable: func() bool { return true },
				OnFocus:   func() { focused.Set(true) },
				OnBlur:    func() { focused.Set(false) },
				Style: core.Style{
					Width:        core.Pct(100),
					MaxWidth:     app.Chat.MaxWidth(760),
					Padding:      core.All(12),
					CornerRadius: 10,
					BorderWidth:  1,
					Gap:          8,
					FlexShrink:   core.NoShrink,
					FocusVisible: ui.FocusRing(2),
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Raised(), BorderColor: tone()}
				},
				Children: []core.Node{
					core.Show{
						When: focused.Get,
						Then: func(cx *core.Scope) core.Node {
							return shortcuts.ScopedBindings(app, state.ScopeSlot, func(id string) {
								if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
									a.Run(app)
								}
							})
						},
					},
					core.Show{
						When: func() bool { return current.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								slotHeader(cx, app),
								core.Each(func() []string {
									if k := current.Get(); k != "" {
										return []string{k}
									}
									return nil
								}, func(k string) string { return k }, func(cx *core.Scope, key func() string, _ func() int) core.Node {
									var card state.SlotCard
									for _, c := range slot.Cards.GetUntracked() {
										if c.Key == key() {
											card = c
										}
									}
									return slotCardBody(cx, app, card, focused.Get)
								}),
							}
						},
						Else: func(cx *core.Scope) core.Node { return slotNextLine(cx, app, focused.Get) },
					},
				},
			}
		},
	}
}

// slotHeader names the session the card on show comes from and, with the count of cards, steps through them.
func slotHeader(cx *core.Scope, app *state.AppState) core.Node {
	slot := app.Slot
	colors := ui.ColorsOf(cx)
	count := func() int { return len(slot.Cards.Get()) }
	return core.View{
		TestID: "attention-header",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.Text{
				TestID: "attention-source",
				ContentFunc: func() string {
					c, _, _ := slot.Current()
					if c.Kind == state.SlotGitRecovery {
						return "Git"
					}
					return reviewdata.NonEmpty(c.Session.Title, c.Session.Provider, c.Session.ID)
				},
				MaxLines:  1,
				Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			core.Text{
				TestID: "attention-counter",
				ContentFunc: func() string {
					_, i, _ := slot.Current()
					return strconv.Itoa(i+1) + "/" + strconv.Itoa(count())
				},
				Style:     core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			core.Show{
				When: func() bool { return count() > 1 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
						Children: []core.Node{
							motion.IconButton{
								TestID:    "attention-step-prev",
								Icon:      lucide.ChevronLeft,
								Size:      22,
								LabelFunc: shortcuts.Tooltip(cx, app, "attention.prev"),
								OnPress:   func() { slot.Step(-1) },
							},
							motion.IconButton{
								TestID:    "attention-step-next",
								Icon:      lucide.ChevronRight,
								Size:      22,
								LabelFunc: shortcuts.Tooltip(cx, app, "attention.next"),
								OnPress:   func() { slot.Step(1) },
							},
						},
					}
				},
			},
		},
	}
}

// AttentionCard is card c as the attention slot shows it, for Home's detail pane, which decides the selected row's card with the same buttons.
func AttentionCard(cx *core.Scope, app *state.AppState, c state.SlotCard) core.Node {
	return slotCardBody(cx, app, c, func() bool { return false })
}

// slotCardBody is the card of c's kind, which reads what may change while it waits live.
func slotCardBody(cx *core.Scope, app *state.AppState, c state.SlotCard, focused func() bool) core.Node {
	switch c.Kind {
	case state.SlotPermission:
		return permissionCard(cx, app, c, focused)
	case state.SlotQuestion:
		return questionCard(cx, app, c, focused)
	case state.SlotTurnLimit:
		return turnLimitCard(cx, app, c.Session.ID)
	case state.SlotGitRecovery:
		return gitRecoveryCard(cx, app)
	case state.SlotUsageLimit:
		return usageLimitCard(cx, app, c.Session.ID)
	case state.SlotCompactHandoff:
		return compactHandoffCard(cx, app, c.Session.ID)
	case state.SlotMoveProposal:
		return sessionMoveProposalCard(cx, app, c.Session.ID)
	case state.SlotMoved:
		return sessionMovedCard(cx, app, c.Session.ID)
	case state.SlotRuleProposal:
		return ruleProposalCard(cx, app, c.Session.ID, strings.TrimPrefix(c.Key, "rule:"))
	}
	return core.Group{}
}

// slotCardTone is the color of a card's edge: amber for what the user must decide or continue, red for a git failure, the accent for an offer and the border for a moved session.
func slotCardTone(cx *core.Scope, k state.SlotCardKind) core.Color {
	colors := ui.ColorsOf(cx)
	switch k {
	case state.SlotPermission, state.SlotTurnLimit, state.SlotUsageLimit:
		return theme.StatusWarning(cx.Dark())
	case state.SlotGitRecovery:
		return theme.StatusDanger(cx.Dark())
	case state.SlotMoved:
		return colors.Border()
	}
	return colors.Accent()
}

// permissionCard is a permission request of session sessionID, with the decision buttons answering it.
func permissionCard(cx *core.Scope, app *state.AppState, c state.SlotCard, focused func() bool) core.Node {
	p := c.Permission
	colors := ui.ColorsOf(cx)
	decide := func(dec protocol.PermissionDecision) func() {
		return func() { app.DecidePermission(c, dec, "") }
	}
	// An agent that puts the command into the tool's name has no tool-wide answer worth offering beside the command's.
	toolWide := core.Node(core.Group{})
	if len(p.AlwaysRules) > 0 && p.ToolName != "" && !strings.Contains(p.ToolName, " ") {
		toolWide = motion.Action{
			TestID:   "perm-allow-always-tool",
			TextFunc: func() string { return locales.PermissionAllowAlwaysAny(cx, workspace.ClipLabel(p.ToolName, 40)) },
			Variant:  ui.ButtonSecondary,
			Size:     ui.SizeSmall,
			OnPress:  decide(protocol.PermissionAllowAlways),
		}
	}
	return core.View{
		TestID: "permission-card",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Icon(lucide.ShieldAlert, 16, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
					theme.Textf(func() string { return locales.PermissionTitle(cx) + " · " + p.ToolName }, 13, ui.Medium, colors.Text),
				},
			},
			core.Text{
				Content:   reviewdata.NonEmpty(p.Command, p.Description),
				Style:     core.Style{FontFamily: ui.Mono, FontSize: 12},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			autoReviewNoteRow(cx, p.AutoReview),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
				Children: []core.Node{
					slotKeyed(cx, app, focused, "attention.approve", motion.Action{
						TestID:   "perm-allow-once",
						TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress:  decide(protocol.PermissionAllowOnce),
					}),
					slotKeyed(cx, app, focused, "attention.approve_always", motion.Action{
						TestID:   "perm-allow-always",
						TextFunc: func() string { return alwaysAllowText(cx, p) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.AlwaysAllowCard(c) },
					}),
					toolWide,
					slotKeyed(cx, app, focused, "attention.deny", motion.Action{
						TestID:   "perm-deny",
						TextFunc: func() string { return locales.PermissionDeny(cx) },
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress:  decide(protocol.PermissionDeny),
					}),
				},
			},
		},
	}
}

// alwaysAllowText names what "always allow" covers from then on, so the user sees it before pressing.
func alwaysAllowText(cx *core.Scope, p protocol.SessionPermissionRequest) string {
	switch {
	case len(p.AlwaysRules) == 0:
		return locales.PermissionAllowAlways(cx)
	case p.AlwaysRules[0].Exact:
		return locales.PermissionAllowAlwaysExact(cx)
	}
	return locales.PermissionAllowAlwaysCommand(cx, workspace.ClipLabel(protocol.PermissionRulesText(p.AlwaysRules), 48))
}

// slotNextLine is what the emptied slot shows for a few seconds: the next workspace that needs the user, which Enter or Open opens where it waits.
func slotNextLine(cx *core.Scope, app *state.AppState, focused func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	next := func() (protocol.Workspace, state.AttentionKind) {
		id := app.Slot.Next.Get()
		for _, w := range app.Workspaces.Get() {
			if w.ID == id {
				kind, _, _ := state.WorkspaceAttention(w, app.Sessions.Get(), time.Now())
				return w, kind
			}
		}
		return protocol.Workspace{}, state.AttentionIdle
	}
	kind := func() state.AttentionKind { _, k := next(); return k }
	return core.View{
		TestID: "attention-next",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				k := kind()
				return theme.Icon(theme.AttentionGlyph(k), 15, func() core.Color { return theme.AttentionColor(k, cx.Dark(), colors.Faint()) })
			}),
			core.Text{
				ContentFunc: func() string {
					w, _ := next()
					return locales.AttentionNextWorkspace(cx, reviewdata.NonEmpty(w.Title, w.Branch))
				},
				MaxLines:  1,
				Style:     core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
			},
			slotKeyed(cx, app, focused, "attention.primary", motion.Action{
				TestID:   "attention-next-open",
				TextFunc: func() string { return locales.AttentionOpenNext(cx) },
				Variant:  ui.ButtonSecondary,
				Size:     ui.SizeSmall,
				OnPress:  func() { app.Slot.Primary() },
			}),
		},
	}
}

// slotKeyed puts the key of slot action id before button while the slot has the keyboard focus, where the key works.
func slotKeyed(cx *core.Scope, app *state.AppState, focused func() bool, id string, button core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	key := func() string { return shortcuts.Display(cx, app.Shell.ShortcutCombo(id)) }
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			core.Show{
				When: func() bool { return focused() && key() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID:    "attention-key-" + id,
						Style:     core.Style{Padding: core.Symmetric(1, 5), CornerRadius: 4, BorderWidth: 1},
						StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line(), Background: colors.Inset()} },
						Children: []core.Node{
							core.Text{
								ContentFunc: key,
								Style:       core.Style{FontSize: 11, FontFamily: ui.Mono},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					}
				},
			},
			button,
		},
	}
}
