package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// gitRecoveryTitle names a recoverable git failure.
func gitRecoveryTitle(cx *core.Scope, f *state.GitFailure) string {
	switch {
	case f.Kind == state.GitRecoveryCommit:
		return locales.GitRecoveryCommitHook(cx)
	case f.Kind == state.GitRecoveryPush:
		return locales.GitRecoveryPushRejected(cx)
	case !f.Paused:
		return locales.GitRecoveryMergeAborted(cx, f.BaseBranch)
	}
	switch f.Operation {
	case protocol.GitOperationMerge:
		return locales.GitRecoveryMergeStopped(cx)
	case protocol.GitOperationRebase:
		return locales.GitRecoveryRebaseStopped(cx)
	case protocol.GitOperationCherryPick:
		return locales.GitRecoveryCherryPickStopped(cx)
	}
	return locales.GitRecoveryConflicts(cx)
}

// gitRecoveryCard offers the selected workspace's failed commit hook, rejected push or conflicted merge, rebase or cherry-pick to an agent, with an optional extra instruction and the agent to send it to (Orca's "Fix with agent").
func gitRecoveryCard(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	rec := app.GitRecovery
	return core.Show{
		When: func() bool { return rec.Active() != nil },
		Then: func(cx *core.Scope) core.Node {
			failure := func() *state.GitFailure {
				if f := rec.Active(); f != nil {
					return f
				}
				return &state.GitFailure{}
			}
			return core.View{
				TestID: "git-recovery-card",
				Style:  core.Style{Padding: core.Symmetric(10, 12), Gap: 8, Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							ui.Icon(lucide.CircleAlert, 15, func() core.Color { return theme.StatusDanger(cx.Dark()) }),
							core.Text{
								TestID:      "git-recovery-title",
								ContentFunc: func() string { return gitRecoveryTitle(cx, failure()) },
								MaxLines:    1,
								Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
							core.Show{
								When: func() bool { return len(failure().ConflictFiles) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return ui.Textf(func() string { return locales.GitRecoveryConflictCount(cx, len(failure().ConflictFiles)) }, 11.5, ui.Regular, colors.Muted)
								},
							},
							// Conflicts git is stopped on stay until they are resolved, so only a recorded failure can be dismissed.
							core.Show{
								When: func() bool { return !failure().Paused },
								Then: func(cx *core.Scope) core.Node {
									return ui.IconButton{
										TestID:    "git-recovery-dismiss",
										Icon:      lucide.X,
										Size:      22,
										LabelFunc: func() string { return locales.ActionClose(cx) },
										OnPress:   rec.Dismiss,
									}
								},
							},
						},
					},
					core.Show{
						When: func() bool { f := failure(); return f.Output != "" || len(f.ConflictFiles) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Scroll{
								Style:     core.Style{MaxHeight: core.Pt(140), CornerRadius: 6, BorderWidth: 1},
								StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Line()} },
								Children: []core.Node{
									core.Text{
										TestID: "git-recovery-details",
										ContentFunc: func() string {
											if f := failure(); f.Output != "" {
												return f.Output
											}
											return strings.Join(failure().ConflictFiles, "\n")
										},
										Selectable: core.SelectableOn,
										Style:      core.Style{Padding: core.All(8), FontFamily: ui.Mono, FontSize: 11},
										StyleFunc:  func() core.Style { return core.Style{Color: colors.Muted()} },
									},
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.Input{
								TestID:          "git-recovery-instruction",
								Value:           rec.Instruction.Get,
								OnChange:        rec.Instruction.Set,
								OnSubmit:        func(string) { rec.Send() },
								PlaceholderFunc: func() string { return locales.GitRecoveryInstruction(cx) },
								LabelFunc:       func() string { return locales.GitRecoveryInstruction(cx) },
								Style:           core.Style{FlexGrow: 1, Height: core.Pt(28)},
							},
							ui.Select[string]{
								TestID:    "git-recovery-target",
								Style:     core.Style{Width: core.Pt(150), Height: core.Pt(28), FontSize: 12},
								LabelFunc: func() string { return locales.GitRecoveryTarget(cx) },
								Value:     rec.EffectiveTarget,
								OnChange:  rec.Target.Set,
								OptionsFunc: func() []ui.Option[string] {
									agents := rec.TargetAgents()
									out := make([]ui.Option[string], 0, len(agents)+1)
									for _, a := range agents {
										label := a.Title
										if strings.TrimSpace(label) == "" {
											label = a.Provider
										}
										out = append(out, ui.Option[string]{Value: a.ID, Label: label, Leading: theme.ProviderMark{Provider: a.Provider, Extends: app.ProviderExtends(a.Provider), Size: 14}})
									}
									return append(out, ui.Option[string]{Value: state.GitRecoveryNewAgent, Label: locales.AgentNew(cx)})
								},
							},
							ui.Button{
								TestID:   "git-recovery-send",
								TextFunc: func() string { return locales.GitRecoveryFix(cx) },
								Icon:     lucide.Bot,
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								Busy:     rec.Busy,
								Disabled: func() bool { return !rec.CanSend() },
								OnPress:  rec.Send,
							},
						},
					},
				},
			}
		},
	}
}
