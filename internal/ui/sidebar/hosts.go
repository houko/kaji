package sidebar

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
)

// hostBadge is a small pill with the host's identity color and name (Paseo hosts/host-badge.tsx).
func hostBadge(cx *core.Scope, name, color string) core.Node {
	if color == "" {
		color = theme.DeriveIdentityName(name)
	}
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(1, 6), CornerRadius: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			return core.Style{Background: theme.IdentityTint(color, cx.Dark())}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink, Background: theme.IdentityFill(color)}},
			core.Text{
				Content:  name,
				MaxLines: 1,
				Style:    core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style {
					return core.Style{Color: theme.IdentityForeground(color, cx.Dark())}
				},
			},
		},
	}
}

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
							ui.Textf(func() string { return locales.HostOtherHosts(cx) }, 11, ui.Medium, colors.Faint),
						},
					},
					core.Each(func() []state.HostWorkspace {
						query := strings.ToLower(strings.TrimSpace(app.SidebarFilter.Get()))
						all := app.RemoteWorkspaces.Get()
						if query == "" {
							return all
						}
						out := make([]state.HostWorkspace, 0, len(all))
						for _, hw := range all {
							if strings.Contains(strings.ToLower(hw.Workspace.Title+" "+hw.Workspace.Branch+" "+hw.HostName), query) {
								out = append(out, hw)
							}
						}
						return out
					}, func(hw state.HostWorkspace) string { return hw.HostID + "/" + hw.Workspace.ID },
						func(cx *core.Scope, item func() state.HostWorkspace, _ func() int) core.Node {
							return otherHostRow(cx, app, item, onDismiss)
						}),
				},
			}
		},
	}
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
	row := base.Button{
		TestID:    "host-ws-row-" + hw.HostID + "-" + hw.Workspace.ID,
		LabelFunc: func() string { return item().Workspace.Title + ", " + item().HostName },
		OnPress: func(core.PressEvent) {
			app.OpenHostWorkspace(item())
			if onDismiss != nil {
				onDismiss()
			}
		},
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 8), CornerRadius: 8, MinWidth: core.Pt(0)},
		Children: []core.Node{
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
							hostBadge(cx, hw.HostName, hw.HostColor),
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
					ui.MenuItem{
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
