package workspace

import (
	"slices"
	"strconv"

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

// WorkspaceNotice is one of the notices the status bar under the workspace header can show.
type WorkspaceNotice int

// The notices, most pressing first.
const (
	NoticeUntrusted WorkspaceNotice = iota
	NoticeRecovery
	NoticeSetup
	NoticeMirror
	noticeArchived
)

// WorkspaceNotices lists the notices that apply to ws, most pressing first: a checkout from an untrusted fork, a removed worktree to recover, a setup that runs, failed or waits for approval, a mirror, and an archived workspace. A workspace whose worktree needs recovering says so rather than that it is archived, and has no setup to show.
func WorkspaceNotices(ws *protocol.Workspace, rec *protocol.WorkspaceRecoveryState, setup *protocol.WorkspaceSetupSnapshot, mirror *protocol.MirrorSnapshot) []WorkspaceNotice {
	if ws == nil {
		return nil
	}
	recovering := RecoveryNeedsBanner(rec)
	var out []WorkspaceNotice
	if ws.UntrustedSource != nil {
		out = append(out, NoticeUntrusted)
	}
	if recovering {
		out = append(out, NoticeRecovery)
	}
	if !ws.Archived && !recovering && setup != nil && setup.Status != "" && setup.Status != protocol.SetupCompleted {
		out = append(out, NoticeSetup)
	}
	if mirror != nil {
		out = append(out, NoticeMirror)
	}
	if ws.Archived && !recovering {
		out = append(out, noticeArchived)
	}
	return out
}

// noticeRow lays out a notice: what it says on the left, its own buttons on the right.
func noticeRow(testID string, children ...core.Node) core.Node {
	return core.View{
		TestID: testID,
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(6, 14),
			Gap:            10,
			MinWidth:       core.Pt(0),
		},
		Children: children,
	}
}

// statusBar is the one bar under the workspace header: it shows the most pressing notice with its buttons, and a "+n" that lists the others with theirs.
func statusBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	notices := core.NewMemoFunc(cx, func() []WorkspaceNotice {
		ws := app.SelectedWorkspace()
		var mirror *protocol.MirrorSnapshot
		if ws != nil {
			mirror = app.Mirror.ForWorkspace(*ws)
		}
		return WorkspaceNotices(ws, app.SelectedWorkspaceRecovery(), app.SelectedWorkspaceSetup(), mirror)
	}, slices.Equal)
	// top is the notice the bar shows, so the bar keeps its notice's view while the others come and go; rest are those under "+n".
	top := core.NewMemo(cx, func() WorkspaceNotice {
		if n := notices.Get(); len(n) > 0 {
			return n[0]
		}
		return noticeArchived
	})
	rest := func() []WorkspaceNotice {
		if n := notices.Get(); len(n) > 1 {
			return n[1:]
		}
		return nil
	}
	moreOpen := core.NewSignal(cx, false)
	notice := func(cx *core.Scope, n WorkspaceNotice) core.Node {
		switch n {
		case NoticeUntrusted:
			return untrustedWorkspaceBanner(cx, app)
		case NoticeRecovery:
			return recoveryBanner(cx, app)
		case NoticeSetup:
			return setupBanner(cx, app)
		case NoticeMirror:
			return mirrorBar(cx, app)
		}
		return archivedBanner(cx, app)
	}
	return core.Show{
		When: func() bool { return len(notices.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "workspace-status-bar",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node { return notice(cx, top.Get()) }),
						},
					},
					core.Show{
						When: func() bool { return len(rest()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Padding: core.Edges{Right: 10}, FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.Popover{
										TestID:       "workspace-status-more",
										Open:         moreOpen.Get,
										OnOpenChange: func(o bool, _ base.Reason) { moreOpen.Set(o) },
										Placement:    core.PlaceBottom,
										Align:        core.AlignEnd,
										LabelFunc:    func() string { return locales.WorkspaceStatusMore(cx, len(rest())) },
										Trigger: ui.Button{
											TextFunc: func() string { return "+" + strconv.Itoa(len(rest())) },
											Variant:  ui.ButtonGhost,
											Size:     ui.SizeSmall,
										},
										Style: core.Style{Padding: core.All(4), Gap: 0, MinWidth: core.Pt(420), MaxWidth: core.Pt(560)},
										Children: []core.Node{
											core.Each(rest, func(n WorkspaceNotice) int { return int(n) },
												func(cx *core.Scope, item func() WorkspaceNotice, _ func() int) core.Node {
													return notice(cx, item())
												}),
										},
									},
								},
							}
						},
					},
				},
			}
		},
	}
}

// archivedBanner is the status bar's notice of an archived workspace, with one-click restore.
func archivedBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return noticeRow("archived-workspace-banner",
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				theme.Icon(lucide.Archive, 14, func() core.Color { return core.RGB(0xd97706) }),
				theme.Text(locales.ArchivedWorkspaceBanner(cx), 12, ui.Medium, colors.Text),
			},
		},
		motion.Action{
			TestID:   "btn-unarchive-workspace",
			TextFunc: func() string { return locales.ActionUnarchive(cx) },
			Icon:     lucide.RotateCcw,
			Variant:  ui.ButtonSecondary,
			Size:     ui.SizeSmall,
			OnPress: func() {
				if ws := app.SelectedWorkspace(); ws != nil {
					app.UnarchiveWorkspace(ws.ID)
				}
			},
		},
	)
}
