package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// proxySection is the proxy of the active host, and the hosts reached without it once there is one.
func proxySection(cx *core.Scope, app *state.AppState) core.Node {
	// tested is what the last test said, nil before the first one. A running test has no text yet.
	tested := core.NewSignal[*state.ProxyOutcome](cx, nil)
	onHostChange(cx, app, func() { tested.Set(nil) })
	field := func(cx *core.Scope, id string, of func(*protocol.ProxyConfig) *string, label func(*core.Scope) string, placeholder string) core.Node {
		text := newHostField(cx, app, func() string {
			p := app.DaemonConfig.Get().Proxy
			return *of(&p)
		})
		save := func() {
			if v, changed := text.Edit(); changed {
				tested.Set(nil)
				// The host may take a password out of the address, so what it saved shows from then on.
				app.UpdateDaemonConfig(func(c *protocol.DaemonConfig) { *of(&c.Proxy) = v }, func(protocol.DaemonConfig) { text.Saved(v) })
			}
		}
		return motion.Input{
			TestID:          id,
			Value:           text.Get,
			OnChange:        text.Set,
			OnBlur:          save,
			OnSubmit:        func(string) { save() },
			PlaceholderFunc: func() string { return placeholder },
			LabelFunc:       func() string { return label(cx) },
			StyleFunc:       fieldWidth(cx, 260),
		}
	}
	return core.Show{
		When: func() bool { return app.ServerInfo.Get().Features.Proxy },
		Then: func(cx *core.Scope) core.Node {
			return hostValues{app, []core.Node{motion.FormSection{Children: []core.Node{
				settingItem(cx, app, "daemon.proxy", motion.FormRow{
					TitleFunc: func() string { return locales.SettingsProxy(cx) },
					DetailFunc: func() string {
						if app.DaemonConfig.Get().Proxy.PasswordSet {
							return locales.SettingsProxyPasswordSaved(cx)
						}
						return locales.SettingsProxyDetail(cx)
					},
					Control: field(cx, "settings-proxy", func(c *protocol.ProxyConfig) *string { return &c.URL }, locales.SettingsProxy, "http://127.0.0.1:7890"),
				}),
				core.Show{
					When: func() bool { return app.DaemonConfig.Get().Proxy.URL != "" },
					Then: func(cx *core.Scope) core.Node {
						return settingItem(cx, app, "daemon.proxy-bypass", motion.FormRow{
							TitleFunc: func() string { return locales.SettingsProxyBypass(cx) },
							Control:   field(cx, "settings-proxy-bypass", func(c *protocol.ProxyConfig) *string { return &c.Bypass }, locales.SettingsProxyBypass, "example.com, 10.0.0.0/8"),
						})
					},
				},
				core.Show{
					When: func() bool {
						return app.ServerInfo.Get().Features.ProxyTest && app.DaemonConfig.Get().Proxy.URL != ""
					},
					Then: func(cx *core.Scope) core.Node {
						testing := func() bool { r := tested.Get(); return r != nil && r.Text == "" }
						return settingItem(cx, app, "daemon.proxy-connection", motion.FormRow{
							TitleFunc: func() string { return locales.SettingsProxyConnection(cx) },
							DetailFunc: func() string {
								r := tested.Get()
								switch {
								case testing():
									return locales.McpTesting(cx)
								case r == nil || r.Proxy != "" && r.Proxy != app.DaemonConfig.Get().Proxy.URL:
									return ""
								}
								return r.Text
							},
							Control: motion.Action{
								TestID:   "settings-proxy-test",
								TextFunc: func() string { return locales.McpTest(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: testing,
								OnPress: func() {
									running := &state.ProxyOutcome{}
									tested.Set(running)
									app.TestProxy(func(o state.ProxyOutcome) {
										// Another address or another host came up meanwhile.
										if tested.GetUntracked() == running {
											tested.Set(&o)
										}
									})
								},
							},
						})
					},
				},
			}}}}
		},
	}
}
