package sidebar

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// otherHostWorkspaces lists the workspaces of every other saved host under its name, which folds them and starts another one there; choosing a workspace switches hosts and opens it.
func otherHostWorkspaces(cx *core.Scope, app *state.AppState, onDismiss func()) core.Node {
	return core.Show{
		When: func() bool { return len(app.OtherHosts(app.SidebarFilter.Get())) > 0 && !app.ShowArchived.Get() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "sidebar-other-hosts",
				Style:  core.Style{Gap: 2, Margin: core.Edges{Top: 12}},
				Children: []core.Node{
					core.EachFunc(func() []state.HostGroup { return app.OtherHosts(app.SidebarFilter.Get()) }, func(h state.HostGroup) string { return h.ID }, equalHostGroup,
						func(cx *core.Scope, item func() state.HostGroup, _ func() int) core.Node {
							return otherHost(cx, app, item, onDismiss)
						}),
				},
			}
		},
	}
}

// otherHost is one host's group: its name with a button for a new workspace there, then its workspaces.
func otherHost(cx *core.Scope, app *state.AppState, item func() state.HostGroup, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	id := item().ID
	folded := func() bool { return app.Shell.HostFolded(id) }
	empty := func() bool { return len(item().Workspaces) == 0 }
	return core.View{
		TestID: "sidebar-host-" + id,
		Style:  core.Style{Gap: 2},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.Edges{Top: 4, Right: 6}},
				Children: []core.Node{
					motion.Button{
						TestID:    "sidebar-host-toggle-" + id,
						LabelFunc: func() string { return hostGroupLabel(cx, item()) },
						Expanded:  func() bool { return !folded() },
						Disabled:  empty,
						OnPress:   func(core.PressEvent) { app.Shell.ToggleHost(id) },
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(3, 6), FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc: func() core.Style {
							if item().Offline {
								return core.Style{Opacity: core.Alpha(0.5)}
							}
							return core.Style{}
						},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								switch {
								case empty():
									return core.View{Style: core.Style{Width: core.Pt(12)}}
								case folded():
									return theme.Icon(lucide.ChevronRight, 12, colors.Faint)
								}
								return theme.Icon(lucide.ChevronDown, 12, colors.Faint)
							}),
							shellkit.HostBadge(cx, "", func() string { return item().Name }, func() string { return item().Color }),
							core.View{Style: core.Style{FlexGrow: 1}},
							core.Show{When: func() bool { return folded() && !empty() }, Then: func(cx *core.Scope) core.Node {
								return statusGlyph(cx, "sidebar-host-status-"+id, func() state.AttentionKind { return hostGroupKind(app, item()) }, colors.Faint)
							}},
							core.Show{When: func() bool { return !empty() }, Then: func(*core.Scope) core.Node {
								return core.Text{
									ContentFunc: func() string { return strconv.Itoa(len(item().Workspaces)) },
									Style:       core.Style{FontSize: 11, FontFamily: ui.Mono},
									StyleFunc:   theme.Colored(colors.Faint),
								}
							}},
						},
					},
					motion.IconButton{
						TestID:    "sidebar-host-new-" + id,
						Icon:      lucide.Plus,
						LabelFunc: func() string { return locales.NewWorkspace(cx) + ", " + item().Name },
						Disabled:  func() bool { return item().Offline },
						OnPress: func() {
							app.NewWorkspaceOnHost(id)
							if onDismiss != nil {
								onDismiss()
							}
						},
					},
				},
			},
			core.Show{When: func() bool { return !folded() }, Then: func(cx *core.Scope) core.Node {
				return core.EachFunc(func() []state.HostWorkspace { return item().Workspaces }, func(hw state.HostWorkspace) string { return hw.Workspace.ID }, equalHostWorkspace,
					func(cx *core.Scope, hw func() state.HostWorkspace, _ func() int) core.Node {
						return otherHostRow(cx, app, hw, onDismiss)
					})
			}},
		},
	}
}

// hostGroupKind is the most urgent of what a host's workspaces wait on, which its name shows while they are folded (tracked).
func hostGroupKind(app *state.AppState, h state.HostGroup) state.AttentionKind {
	kind := state.AttentionIdle
	for _, hw := range h.Workspaces {
		k, _ := app.HostWorkspaceAttention(hw)
		kind = min(kind, k)
	}
	return kind
}

// hostGroupLabel is what assistive technology reads for a host's group.
func hostGroupLabel(cx *core.Scope, h state.HostGroup) string {
	label := h.Name
	if n := len(h.Workspaces); n > 0 {
		label += ", " + strconv.Itoa(n)
	}
	if h.Offline {
		label += ", " + locales.HostDisconnected(cx)
	}
	return label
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
