package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteControlDotAvailable reports whether this computer shows that it is being controlled as a dot floating over every app at the top of the screen; where it cannot, the app's window shows RemoteControlNotice instead.
func RemoteControlDotAvailable(cx *core.Scope) bool {
	return desktop.IsAvailable(cx) && desktop.CanDockPanels(cx)
}

// RemoteControlDot opens the dot that floats at the top of the screen, over every app and on every Space, while another device controls this computer: an orange dot that opens, under the pointer or a click, into who is in control and a button that ends it. It never takes the keyboard from the app being controlled, and it stays out of the picture the other device sees.
func RemoteControlDot(cx *core.Scope, app *state.AppState) {
	rd := app.RemoteDesktop
	panel := desktop.OpenPanel(cx, desktop.PanelOptions{
		Width: 420, Height: 56, FitContent: true, Transparent: true, NoActivate: true, ExcludeFromCapture: true,
		Dock: desktop.PanelDock{Edge: core.PlaceTop, Margin: 4},
	}, func(pcx *core.Scope) core.Node {
		// On every Space, over other apps' full screen ones too, as the controlled app may be one.
		if desktop.CanSetWindowWorkspaces(pcx) {
			desktop.SetWindowWorkspaces(pcx, desktop.WindowWorkspacesAll)
		}
		return remoteControlDotBody(pcx, app)
	})
	cx.Effect(func() {
		on := len(rd.ControlledBy()) > 0
		cx.Untrack(func() {
			if on {
				panel.Show()
			} else {
				panel.Hide()
			}
		})
	})
}

func remoteControlDotBody(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	open := core.NewSignal(cx, false)
	text := func() core.Color { return remoteTheme(cx).Text }
	white := func() core.Color { return core.RGB(0xffffff) }
	return core.View{
		TestID: "remote-control-dot",
		// Room around the capsule for its shadow, which a transparent panel clips to its bounds.
		Style: core.Style{Padding: core.All(8), AlignItems: core.AlignCenter},
		Children: []core.Node{
			core.View{
				TestID:       "remote-control-dot-capsule",
				Role:         core.RoleButton,
				LabelFunc:    func() string { return remoteDotText(cx, rd.ControlledBy()) },
				Expanded:     open.Get,
				OnMouseEnter: func(core.MouseEvent) { open.Set(true) },
				OnMouseLeave: func(core.MouseEvent) { open.Set(false) },
				// A click opens it too, where no pointer hovers; the pointer leaving closes it.
				Style:   core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}},
				OnPress: func(core.PressEvent) { open.Set(true) },
				StyleFunc: func() core.Style {
					c := remoteTheme(cx)
					s := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Height: core.Pt(30), MinWidth: core.Pt(30), CornerRadius: 15,
						Background: c.Capsule, BorderWidth: 1, BorderColor: c.CapsuleBorder,
						Shadows: []core.BoxShadow{{Offset: core.Point{Y: 2}, Blur: 6, Color: c.CapsuleShadow}}}
					if open.Get() {
						s.Padding = core.Edges{Left: 11, Right: 4}
					} else {
						s.JustifyContent = core.JustifyCenter
					}
					return s
				},
				Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5, Background: core.RGB(0xff9f0a),
						Shadows: []core.BoxShadow{{Spread: 3, Color: core.RGBA(0xff9f0a, 0.28)}}}},
					motion.Reveal{
						When: open.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
								theme.Textf(func() string { return remoteDotText(cx, rd.ControlledBy()) }, 12.5, ui.Semibold, text),
								core.View{
									TestID:    "remote-control-dot-disconnect",
									Role:      core.RoleButton,
									LabelFunc: func() string { return locales.RemoteDesktopDisconnect(cx) },
									OnPress:   func(core.PressEvent) { rd.StopAll() },
									Style: core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}, Height: core.Pt(22), Padding: core.Edges{Left: 10, Right: 10}, CornerRadius: 11, Background: core.RGB(0xff453a),
										AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Hover: &core.Style{Background: core.RGB(0xff6961)}},
									Children: []core.Node{theme.Textf(func() string { return locales.RemoteDesktopDisconnect(cx) }, 12, ui.Semibold, white)},
								},
							}}
						},
					},
				},
			},
		},
	}
}

func remoteDotText(cx *core.Scope, sessions []protocol.RemoteDesktopSession) string {
	for _, s := range sessions {
		if s.ClientName != "" {
			return locales.RemoteDesktopDotBy(cx, s.ClientName)
		}
	}
	return locales.RemoteDesktopDot(cx)
}
