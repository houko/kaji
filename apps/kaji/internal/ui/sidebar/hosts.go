package sidebar

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// otherHostWorkspaces lists the workspaces of every other saved host, each labeled with its host badge; choosing one switches hosts and opens it.
func otherHostWorkspaces(cx *core.Scope, app *state.AppState, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return len(app.RemoteWorkspaces.Get()) > 0 && !app.ShowArchived.Get() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "sidebar-other-hosts",
				Style:  core.Style{Gap: 2, Margin: core.Edges{Top: 12}},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.Symmetric(4, 8)},
						Children: []core.Node{
							theme.Textf(func() string { return locales.HostOtherHosts(cx) }, 11, ui.Medium, colors.Faint),
						},
					},
					core.EachFunc(func() []state.HostWorkspace { return otherHostRows(app) }, func(hw state.HostWorkspace) string { return hw.HostID + "/" + hw.Workspace.ID }, equalHostWorkspace,
						func(cx *core.Scope, item func() state.HostWorkspace, _ func() int) core.Node {
							return otherHostRow(cx, app, item, onDismiss)
						}),
				},
			}
		},
	}
}

// otherHostRows are the other hosts' workspaces the list's filter leaves (tracked).
func otherHostRows(app *state.AppState) []state.HostWorkspace {
	query := app.SidebarFilter.Get()
	all := app.RemoteWorkspaces.Get()
	if query == "" {
		return all
	}
	matcher := state.NewSearchMatcher(query)
	if matcher.Empty() {
		return all
	}
	out := make([]state.HostWorkspace, 0, len(all))
	for i := range all {
		hw := &all[i]
		if matcher.Matches3(hw.Workspace.Title, hw.Workspace.Branch, hw.HostName) {
			out = append(out, *hw)
		}
	}
	return out
}

func otherHostRow(cx *core.Scope, app *state.AppState, item func() state.HostWorkspace, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	hw := item()
	initial := "W"
	if t := strings.TrimSpace(hw.Workspace.Title); t != "" {
		initial = strings.ToUpper(string([]rune(t)[0]))
	}
	key := hw.Workspace.ProjectID
	if key == "" {
		key = hw.Workspace.Title
	}
	kind := func() state.AttentionKind { k, _ := app.HostWorkspaceAttention(item()); return k }
	offline := func() bool { _, off := app.HostWorkspaceAttention(item()); return off }
	row := motion.Button{
		TestID: "host-ws-row-" + hw.HostID + "-" + hw.Workspace.ID,
		LabelFunc: func() string {
			label := item().Workspace.Title + ", " + item().HostName
			if offline() {
				label += ", " + locales.HostDisconnected(cx)
			}
			return label
		},
		OnPress: func(core.PressEvent) {
			app.OpenHostWorkspace(item())
			if onDismiss != nil {
				onDismiss()
			}
		},
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 8), CornerRadius: 8, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			if offline() {
				return core.Style{Opacity: core.Alpha(0.5)}
			}
			return core.Style{}
		},
		Children: []core.Node{
			statusGlyph(cx, "host-ws-status-"+hw.HostID+"-"+hw.Workspace.ID, kind, colors.Faint),
			core.View{
				Style: core.Style{Width: core.Pt(22), Height: core.Pt(22), CornerRadius: 5, FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: theme.IdentityFill(theme.DeriveIdentityName(key))},
				Children: []core.Node{
					core.Text{Content: initial, Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: core.RGB(0xffffff)}},
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 3},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Workspace.Title },
						MaxLines:    1,
						Style:       core.Style{FontSize: 13},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
						Children: []core.Node{
							shellkit.HostBadge(cx, "", func() string { return item().HostName }, func() string { return item().HostColor }),
							core.Show{
								When: func() bool { return item().Workspace.Branch != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return item().Workspace.Branch },
										MaxLines:    1,
										Style:       core.Style{FontSize: 11, FlexShrink: core.Shrink(1)},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
									}
								},
							},
						},
					},
				},
			},
		},
	}
	// A workspace of a host the local daemon is linked to can be mirrored into a checkout on this machine.
	return core.Show{
		When: func() bool { return app.Mirror.CanMirror(item().ServerID) },
		Then: func(cx *core.Scope) core.Node {
			return ui.ContextMenu{
				Trigger: row,
				Children: []core.Node{
					motion.MenuItem{
						TestID:   "host-ws-mirror-" + hw.HostID + "-" + hw.Workspace.ID,
						TextFunc: func() string { return locales.WorkspaceMirrorAction(cx) },
						Icon:     lucide.FolderSync,
						OnSelect: func() {
							w := item()
							app.Mirror.Open(state.MirrorSource{ServerID: w.ServerID, HostName: w.HostName, Workspace: w.Workspace})
						},
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node { return row },
	}
}
