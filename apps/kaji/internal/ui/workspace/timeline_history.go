package workspace

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// timelineHistoryStart is the transcript's first child while older history exists: a button that loads the previous page of whole turns. chat.Conversation has no hook for the scroll reaching the transcript's start, so older history loads on demand instead of on scroll.
func timelineHistoryStart(cx *core.Scope, app *state.AppState, sessionID func() string, view func() *state.TimelineView) core.Node {
	return core.Show{
		When: func() bool {
			v := view()
			return v != nil && v.HasOlder.Get()
		},
		Then: func(cx *core.Scope) core.Node {
			loading := func() bool {
				v := view()
				return v != nil && v.LoadingOlder.Get()
			}
			return core.View{
				Style: core.Style{AlignItems: core.AlignCenter},
				Children: []core.Node{
					motion.Action{
						TestID:   "timeline-load-older",
						TextFunc: func() string { return locales.TimelineLoadOlder(cx) },
						Icon:     lucide.ChevronsUp,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						Busy:     loading,
						OnPress:  func() { app.LoadOlderTimeline(core.Untracked(cx, sessionID)) },
					},
				},
			}
		},
	}
}

// timelineSyncStatus floats over the top of the conversation while its host is offline, while a behind chat catches up, and after a catch-up failed, where it offers a retry. A host that does not come back by itself says why, with what may bring it back.
func timelineSyncStatus(cx *core.Scope, app *state.AppState, sessionID func() string, view func() *state.TimelineView) core.Node {
	colors := ui.ColorsOf(cx)
	status := func() state.TimelineSyncStatus {
		v := view()
		if v == nil {
			return state.TimelineSynced
		}
		if c := app.ConnStatus.Get(); c != "connected" && c != "" {
			return "reconnecting"
		}
		return v.Status.Get()
	}
	return core.Show{
		When: func() bool { return status() != state.TimelineSynced },
		Then: func(cx *core.Scope) core.Node {
			problem := func() string { return shellkit.ConnProblem(cx, app) }
			expanded := core.NewSignal(cx, false)
			label := func() string {
				if p := problem(); p != "" {
					return p
				}
				switch status() {
				case state.TimelineUpdating:
					return locales.TimelineUpdating(cx)
				case state.TimelineSyncFailed:
					return locales.TimelineSyncFailed(cx)
				default:
					return locales.TimelineReconnecting(cx)
				}
			}
			failed := func() bool { return problem() != "" || status() == state.TimelineSyncFailed }
			return core.View{
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(8),
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					AlignItems:     core.AlignCenter,
					ZIndex:         20,
					PointerEvents:  core.PointerEventsBoxNone,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.View{
						TestID: "timeline-sync-status",
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							Padding:      core.Symmetric(5, 12),
							MaxWidth:     core.Pt(640),
							CornerRadius: 16,
							BorderWidth:  1,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Raised(), BorderColor: colors.Border()}
						},
						Children: []core.Node{
							core.Show{
								When: failed,
								Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.CircleAlert, 14, colors.Danger) },
								Else: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 12} },
							},
							core.Show{
								When: func() bool { return problem() != "" },
								Then: func(cx *core.Scope) core.Node {
									// The reason can be the raw words of ssh or the system, so it takes one line until it is pressed.
									return motion.Button{
										TestID: "timeline-sync-problem", LabelFunc: label, Expanded: expanded.Get,
										Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										OnPress: func(core.PressEvent) { expanded.Set(!expanded.GetUntracked()) },
										Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
											lines := 1
											if expanded.Get() {
												lines = 0
											}
											return core.Text{ContentFunc: label, MaxLines: lines, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Text)}
										})},
									}
								},
								Else: func(cx *core.Scope) core.Node { return theme.Textf(label, 12.5, ui.Regular, colors.Text) },
							},
							core.Show{
								When: failed,
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID: "timeline-sync-retry",
										TextFunc: func() string {
											if problem() == "" {
												return locales.TimelineSyncRetry(cx)
											}
											text, _ := shellkit.ConnRemedy(cx, app)
											return text
										},
										Variant: ui.ButtonGhost,
										Size:    ui.SizeSmall,
										OnPress: func() {
											run := func() { app.RetryTimelineSync(core.Untracked(cx, sessionID)) }
											cx.Untrack(func() {
												if problem() != "" {
													_, run = shellkit.ConnRemedy(cx, app)
												}
											})
											run()
										},
									}
								},
							},
						},
					},
				},
			}
		},
	}
}

// timelinePromptsSubmenu lists the chat's human prompts in the chat header's ⋯, which loads them as it opens; choosing one loads history back to it and scrolls there.
func timelinePromptsSubmenu(cx *core.Scope, app *state.AppState, sessionID func() string, view func() *state.TimelineView) core.Node {
	prompts := func() []protocol.TimelinePrompt {
		if v := view(); v != nil {
			return v.Prompts.Get()
		}
		return nil
	}
	return motion.Submenu{
		TestID: "chat-more-timeline",
		Text:   locales.TimelineJumpToPrompt(cx),
		Icon:   lucide.ListOrdered,
		Back:   locales.ShellBack(cx),
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(prompts()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{
						TextFunc: func() string { return locales.TimelineNoPrompts(cx) },
						Disabled: func() bool { return true },
					}
				},
			},
			core.Each(prompts, func(p protocol.TimelinePrompt) int64 { return p.Seq },
				func(cx *core.Scope, item func() protocol.TimelinePrompt, _ func() int) core.Node {
					return motion.MenuItem{
						TestID:   fmt.Sprintf("timeline-prompt-%d", item().Seq),
						TextFunc: func() string { return item().Preview },
						OnSelect: func() { app.JumpToTimelinePrompt(core.Untracked(cx, sessionID), item().Seq) },
					}
				}),
		},
	}
}
