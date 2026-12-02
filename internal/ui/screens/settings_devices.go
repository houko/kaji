package screens

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// shortDuration renders an elapsed time as 45s, 12m, 3h or 2d.
func shortDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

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
	return ui.FormSection{
		TitleFunc: func() string { return locales.DevicesTitle(cx) },
		Children: []core.Node{
			core.Each(app.ConnectedClients.Get, func(c protocol.ConnectedClient) string { return c.SessionID },
				func(cx *core.Scope, item func() protocol.ConnectedClient, _ func() int) core.Node {
					c := item()
					detail := func() string {
						c := item()
						d := locales.DevicesConnectedFor(cx, c.Transport, shortDuration(time.Since(c.ConnectedAt)))
						if c.Platform != "" {
							d += " · " + c.Platform
						}
						return d
					}
					return core.View{
						TestID: "device-row-" + c.SessionID,
						Children: []core.Node{
							ui.FormRow{
								TitleFunc:  func() string { return deviceTitle(item()) },
								DetailFunc: detail,
								Control: core.Show{
									When: func() bool { return item().IsCurrentSession },
									Then: func(cx *core.Scope) core.Node {
										return ui.Badge{TextFunc: func() string { return locales.DevicesThisDevice(cx) }}
									},
									Else: func(cx *core.Scope) core.Node {
										return ui.Button{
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
