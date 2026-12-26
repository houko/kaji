package sheets

import (
	"cmp"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// DiagnosticsSheet is what a report of a fault needs first, and the two reports to copy: this app's and the computer's.
func DiagnosticsSheet(cx *core.Scope, app *state.AppState) core.Node {
	return phone.Sheet{TestID: "diagnostics-dialog", Open: app.DiagnosticsOpen.Get, OnClose: func() { app.DiagnosticsOpen.Set(false) }, Title: func() string { return locales.DiagnosticsTitle(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		fact := func(label func(*core.Scope) string, value func() string) core.Node {
			return phone.OrderFact(cx, "", func() string { return label(cx) }, func() string { return cmp.Or(value(), "—") })
		}
		return core.Group{
			sheetFacts(cx,
				fact(locales.PhSettingsConnection, func() string {
					switch app.ConnStatus.Get() {
					case "connected":
						return locales.HostConnected(cx)
					case "connecting":
						return locales.PhSettingsConnecting(cx)
					}
					return locales.HostDisconnected(cx)
				}),
				fact(locales.DaemonServerId, func() string { return app.ServerInfo.Get().ServerID }),
				fact(locales.DaemonVersionLabel, func() string { return app.ServerInfo.Get().Version }),
				fact(locales.SettingsVersion, func() string {
					return strings.TrimSpace(core.App().Version + " " + runtime.GOOS + "/" + runtime.GOARCH)
				}),
				fact(locales.SettingsProviders, func() string { ready, all := formdata.ReadyProviders(app); return fmt.Sprintf("%d / %d", ready, all) }),
				fact(locales.NavWorkspaces, func() string { return strconv.Itoa(len(app.Workspaces.Get())) }),
				fact(locales.PhSettingsSessions, func() string { return strconv.Itoa(len(app.Sessions.Get())) }),
			),
			core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
				phone.Button{TestID: "btn-copy-daemon-diagnostics", Text: func() string { return locales.DiagnosticsCopyDaemon(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { formdata.CopyDaemonDiagnostics(cx, app) }},
				phone.Button{TestID: "btn-copy-diagnostics", Kind: phone.Primary, Text: func() string { return locales.DiagnosticsCopy(cx) }, OnPress: func() { formdata.CopyDiagnostics(cx, app) }},
			}},
		}
	})}}
}
