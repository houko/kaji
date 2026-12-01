package workspace

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uiterm "github.com/nsgo-dev/nsgo/ui/terminal"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// terminalPane embeds NSGo's Ghostty-powered ui/terminal.View connected over the daemon's binary PTY stream.
func terminalPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)

	return core.View{
		TestID: "pane-terminal",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Terminal tabs toolbar
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 12),
					Borders:        core.Edges{Bottom: 1},
					Gap:            8,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1},
						Children: []core.Node{
							core.Each(app.Terminals.Get, func(t protocol.TerminalInfo) string { return t.ID },
								func(cx *core.Scope, item func() protocol.TerminalInfo, _ func() int) core.Node {
									selected := func() bool { return app.ActiveTerminalID.Get() == item().ID }
									return base.Button{
										LabelFunc: func() string { return item().Title },
										OnPress: func(core.PressEvent) {
											app.AttachTerminal(item())
										},
										Style: core.Style{
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Gap:          6,
											Padding:      core.Symmetric(4, 10),
											CornerRadius: 999,
											BorderWidth:  1,
										},
										StyleFunc: func() core.Style {
											if selected() {
												return core.Style{Background: colors.Raised(), BorderColor: colors.Border(), Color: colors.Text()}
											}
											return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
										},
										Children: []core.Node{
											ui.Icon(lucide.Terminal, 12, ui.Inherited),
											core.Text{ContentFunc: func() string { return item().Title }, Style: core.Style{FontSize: 12}},
										},
									}
								}),
							ui.Button{
								TestID:   "btn-new-terminal",
								TextFunc: func() string { return locales.TerminalNew(cx) },
								Icon:     lucide.Plus,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.CreateAndAttachTerminal() },
							},
						},
					},
					core.Show{
						When: func() bool { return app.ActiveTerminalID.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return ui.IconButton{
								TestID:    "btn-kill-terminal",
								Icon:      lucide.Trash,
								LabelFunc: func() string { return locales.TerminalKill(cx) },
								OnPress: func() {
									tid := app.ActiveTerminalID.GetUntracked()
									cl := app.Client()
									if cl == nil || tid == "" {
										return
									}
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
										defer cancel()
										_ = cl.KillTerminal(ctx, tid)
										app.Scope.Post(func() {
											app.ActiveTerminalID.Set("")
											if ws := app.SelectedWorkspace(); ws != nil {
												app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
											}
										})
									}()
								},
							}
						},
					},
				},
			},

			// Terminal viewport
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool {
							tid := app.ActiveTerminalID.Get()
							return tid != "" && app.LiveTerminal(tid) != nil
						},
						Then: func(cx *core.Scope) core.Node {
							tid := app.ActiveTerminalID.Get()
							lt := app.LiveTerminal(tid)
							if lt == nil || lt.Session == nil {
								return nil
							}
							termTheme := terminal.DarkTheme()
							if !cx.Dark() {
								termTheme = terminal.LightTheme()
							}
							return uiterm.View{
								TestID:   "terminal-view-" + tid,
								Terminal: lt.Session,
								Theme:    termTheme,
								Font:     core.Font{Size: core.Points(app.CodeSize.Get())},
								Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10},
								Children: []core.Node{
									ui.Icon(lucide.Terminal, 24, colors.Muted),
									ui.Text("Interactive workspace terminal", 14, ui.Medium, colors.Text),
									ui.Button{
										TestID:   "btn-start-terminal",
										TextFunc: func() string { return locales.TerminalNew(cx) },
										Icon:     lucide.Plus,
										Variant:  ui.ButtonSecondary,
										OnPress:  func() { app.CreateAndAttachTerminal() },
									},
								},
							}
						},
					},
				},
			},
		},
	}
}
