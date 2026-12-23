package workspace

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// restackTimelineCard is the verification the daemon records when a restack turn ends: the commit count change of a rewrite that kept the final tree, linking to the commits in the git pane, or a warning with the changed files and the reset and keep actions when the tree changed.
func restackTimelineCard(cx *core.Scope, app *state.AppState, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	restack := func() protocol.Restack {
		if r := itemFn().Item.Restack; r != nil {
			return *r
		}
		return protocol.Restack{}
	}
	mismatch := func() bool {
		switch restack().Status {
		case protocol.RestackMismatch, protocol.RestackReset, protocol.RestackKept:
			return true
		}
		return false
	}
	tone := func() core.Color {
		if mismatch() {
			return theme.StatusWarning(cx.Dark())
		}
		return theme.StatusSuccess(cx.Dark())
	}
	confirmReset := core.NewSignal(cx, false)
	resolve := func(action string) {
		cl := app.Client()
		r := restack()
		if cl == nil || r.ID == "" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, err := cl.ResolveRestack(ctx, protocol.WorkspaceRestackResolveRequest{RestackID: r.ID, Action: action})
			app.Scope.Post(func() {
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				if ws := app.SelectedWorkspace(); ws != nil && ws.ID == r.WorkspaceID {
					app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
				}
			})
		}()
	}
	title := func() string {
		r := restack()
		if mismatch() {
			return locales.GitRestackMismatch(cx)
		}
		return locales.GitRestackDone(cx, strconv.Itoa(r.OldCommits), r.NewCommits)
	}
	return core.View{
		TestID:    "restack-card",
		Style:     core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: tone()} },
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Icon(func() *core.SVG {
						if mismatch() {
							return lucide.TriangleAlert()
						}
						return lucide.Layers()
					}, 15, tone),
					core.Text{
						TestID:      "restack-card-title",
						ContentFunc: title,
						Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
				},
			},
			core.Show{
				When: mismatch,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if r := restack(); r.Status == protocol.RestackMismatch {
										return locales.GitRestackMismatchDetail(cx, shortSHA(r.OldHead))
									}
									return locales.GitRestackDone(cx, strconv.Itoa(restack().OldCommits), restack().NewCommits)
								},
								Style:     core.Style{FontSize: 12},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
							},
							core.Each(func() []protocol.RestackFileStat { return restack().Files }, func(f protocol.RestackFileStat) string { return f.Path },
								func(cx *core.Scope, f func() protocol.RestackFileStat, _ func() int) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return f().Path },
												MaxLines:    1,
												Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5, FlexShrink: core.Shrink(1)},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
											},
											core.Text{
												ContentFunc: func() string { return fmt.Sprintf("+%d", f().Additions) },
												Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
												StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} },
											},
											core.Text{
												ContentFunc: func() string { return fmt.Sprintf("-%d", f().Deletions) },
												Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
												StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
											},
										},
									}
								}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return restack().Pushed && restack().Status != protocol.RestackReset },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "restack-card-pushed",
						ContentFunc: func() string { return locales.GitRestackPushed(cx, restack().Branch) },
						Style:       core.Style{FontSize: 12},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					}
				},
			},
			core.Show{
				When: func() bool { s := restack().Status; return s == protocol.RestackReset || s == protocol.RestackKept },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID: "restack-card-outcome",
						ContentFunc: func() string {
							if r := restack(); r.Status == protocol.RestackReset {
								return locales.GitRestackWasReset(cx, r.Branch, shortSHA(r.OldHead))
							}
							return locales.GitRestackKept(cx)
						},
						Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
					}
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap},
				Children: []core.Node{
					core.Show{
						When: func() bool { return restack().Status == protocol.RestackMismatch },
						Then: func(cx *core.Scope) core.Node {
							return core.Group([]core.Node{
								motion.Action{TestID: "restack-reset", TextFunc: func() string { return locales.GitRestackReset(cx) }, Icon: lucide.Undo2, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { confirmReset.Set(true) }},
								motion.Action{TestID: "restack-keep", TextFunc: func() string { return locales.GitRestackKeep(cx) }, Icon: lucide.Check, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { resolve(protocol.RestackActionKeep) }},
							})
						},
					},
					motion.Action{
						TestID:   "restack-view-commits",
						TextFunc: func() string { return locales.GitRestackViewCommits(cx) },
						Icon:     lucide.GitCommitVertical,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.ActivePane.Set(state.PaneGit) },
					},
				},
			},
			motion.AlertDialog{
				TestID:    "restack-reset-dialog",
				Open:      confirmReset.Get,
				TitleFunc: func() string { return locales.GitRestackResetTitle(cx) },
				DescriptionFunc: func() string {
					r := restack()
					return locales.GitRestackResetDescription(cx, r.Branch, shortSHA(r.OldHead))
				},
				OnOpenChange: func(v bool, _ base.Reason) { confirmReset.Set(v) },
				Actions: []ui.AlertAction{
					{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { confirmReset.Set(false) }},
					{
						TestID:   "restack-reset-confirm",
						TextFunc: func() string { return locales.GitRestackReset(cx) },
						Role:     core.AlertDestructive,
						OnPress: func() {
							confirmReset.Set(false)
							resolve(protocol.RestackActionReset)
						},
					},
				},
			},
		},
	}
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
