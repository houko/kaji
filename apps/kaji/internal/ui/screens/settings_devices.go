package screens

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func deviceTitle(c protocol.ConnectedClient) string {
	if c.Name != "" {
		return c.Name
	}
	if c.ClientType != "" {
		return string(c.ClientType)
	}
	return c.SessionID
}

// connectedDevicesSection lists the apps and devices connected to the active daemon, with a disconnect action for every session but this one (Paseo devices/connected-devices-view.tsx).
func connectedDevicesSection(cx *core.Scope, app *state.AppState) core.Node {
	return motion.FormSection{
		TitleFunc: func() string { return locales.DevicesTitle(cx) },
		Children: []core.Node{
			core.Each(app.ConnectedClients.Get, func(c protocol.ConnectedClient) string { return c.SessionID },
				func(cx *core.Scope, item func() protocol.ConnectedClient, _ func() int) core.Node {
					c := item()
					detail := func() string {
						c := item()
						d := locales.DevicesConnectedFor(cx, c.Transport, shellkit.ShortDuration(time.Since(c.ConnectedAt)))
						if c.Platform != "" {
							d += " · " + c.Platform
						}
						return d
					}
					return core.View{
						TestID: "device-row-" + c.SessionID,
						Children: []core.Node{
							motion.FormRow{
								TitleFunc:  func() string { return deviceTitle(item()) },
								DetailFunc: detail,
								Control: core.Show{
									When: func() bool { return item().IsCurrentSession },
									Then: func(cx *core.Scope) core.Node {
										return motion.Badge{TextFunc: func() string { return locales.DevicesThisDevice(cx) }}
									},
									Else: func(cx *core.Scope) core.Node {
										return motion.Action{
											TestID:   "device-disconnect-" + c.SessionID,
											TextFunc: func() string { return locales.DevicesDisconnect(cx) },
											Variant:  ui.ButtonOutline,
											Size:     ui.SizeSmall,
											OnPress:  func() { app.DisconnectClient(item().SessionID) },
										}
									},
								},
							},
						},
					}
				}),
		},
	}
}
