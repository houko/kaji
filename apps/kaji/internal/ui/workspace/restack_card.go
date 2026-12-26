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

// RestackCard is what the desktop's card of a restack and the phone's share.
type RestackCard struct {
	cx  *core.Scope
	app *state.AppState
	row func() protocol.TimelineRow
}

func NewRestackCard(cx *core.Scope, app *state.AppState, row func() protocol.TimelineRow) RestackCard {
	return RestackCard{cx: cx, app: app, row: row}
}

func (c RestackCard) Restack() protocol.Restack {
	if r := c.row().Item.Restack; r != nil {
		return *r
	}
	return protocol.Restack{}
}

// mismatch reports whether the rewrite changed the final tree, whatever the user made of that since.
func (c RestackCard) Mismatch() bool {
	switch c.Restack().Status {
	case protocol.RestackMismatch, protocol.RestackReset, protocol.RestackKept:
		return true
	}
	return false
}

func (c RestackCard) commits() string {
	r := c.Restack()
	return locales.GitRestackDone(c.cx, strconv.Itoa(r.OldCommits), r.NewCommits)
}

func (c RestackCard) Title() string {
	if c.Mismatch() {
		return locales.GitRestackMismatch(c.cx)
	}
	return c.commits()
}

// detail says what a mismatch differs from, and once it is settled what the rewrite did.
func (c RestackCard) Detail() string {
	if r := c.Restack(); r.Status == protocol.RestackMismatch {
		return locales.GitRestackMismatchDetail(c.cx, shortSHA(r.OldHead))
	}
	return c.commits()
}

// settled reports whether the user has decided about a mismatch.
func (c RestackCard) Settled() bool {
	s := c.Restack().Status
	return s == protocol.RestackReset || s == protocol.RestackKept
}

func (c RestackCard) Outcome() string {
	if r := c.Restack(); r.Status == protocol.RestackReset {
		return locales.GitRestackWasReset(c.cx, r.Branch, shortSHA(r.OldHead))
	}
	return locales.GitRestackKept(c.cx)
}

// pushed reports whether the remote still has the old commits.
func (c RestackCard) Pushed() bool {
	r := c.Restack()
	return r.Pushed && r.Status != protocol.RestackReset
}

func (c RestackCard) ResetDescription() string {
	r := c.Restack()
	return locales.GitRestackResetDescription(c.cx, r.Branch, shortSHA(r.OldHead))
}

func (c RestackCard) Resolve(action string) {
	app, cl, r := c.app, c.app.Client(), core.Untracked(c.cx, func() *protocol.Restack { return c.row().Item.Restack })
	if cl == nil || r == nil || r.ID == "" {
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

// restackTimelineCard is the verification the daemon records when a restack turn ends: the commit count change of a rewrite that kept the final tree, linking to the commits in the git pane, or a warning with the changed files and the reset and keep actions when the tree changed.
func restackTimelineCard(cx *core.Scope, app *state.AppState, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	card := NewRestackCard(cx, app, itemFn)
	tone := func() core.Color {
		if card.Mismatch() {
			return theme.StatusWarning(cx.Dark())
		}
		return theme.StatusSuccess(cx.Dark())
	}
	confirmReset := core.NewSignal(cx, false)
	return core.View{
		TestID:    "restack-card",
		Style:     core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: tone()} },
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Icon(func() *core.SVG {
						if card.Mismatch() {
							return lucide.TriangleAlert()
						}
						return lucide.Layers()
					}, 15, tone),
					core.Text{
						TestID:      "restack-card-title",
						ContentFunc: card.Title,
						Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
				},
			},
			core.Show{
				When: card.Mismatch,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{
								ContentFunc: card.Detail,
								Style:       core.Style{FontSize: 12},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
							core.Each(func() []protocol.RestackFileStat { return card.Restack().Files }, func(f protocol.RestackFileStat) string { return f.Path },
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
				When: card.Pushed,
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "restack-card-pushed",
						ContentFunc: func() string { return locales.GitRestackPushed(cx, card.Restack().Branch) },
						Style:       core.Style{FontSize: 12},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					}
				},
			},
			core.Show{
				When: card.Settled,
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "restack-card-outcome",
						ContentFunc: card.Outcome,
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					}
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap},
				Children: []core.Node{
					core.Show{
						When: func() bool { return card.Restack().Status == protocol.RestackMismatch },
						Then: func(cx *core.Scope) core.Node {
							return core.Group([]core.Node{
								motion.Action{TestID: "restack-reset", TextFunc: func() string { return locales.GitRestackReset(cx) }, Icon: lucide.Undo2, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { confirmReset.Set(true) }},
								motion.Action{TestID: "restack-keep", TextFunc: func() string { return locales.GitRestackKeep(cx) }, Icon: lucide.Check, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { card.Resolve(protocol.RestackActionKeep) }},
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
				TestID:          "restack-reset-dialog",
				Open:            confirmReset.Get,
				TitleFunc:       func() string { return locales.GitRestackResetTitle(cx) },
				DescriptionFunc: card.ResetDescription,
				OnOpenChange:    func(v bool, _ base.Reason) { confirmReset.Set(v) },
				Actions: []ui.AlertAction{
					{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { confirmReset.Set(false) }},
					{
						TestID:   "restack-reset-confirm",
						TextFunc: func() string { return locales.GitRestackReset(cx) },
						Role:     core.AlertDestructive,
						OnPress: func() {
							confirmReset.Set(false)
							card.Resolve(protocol.RestackActionReset)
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
