package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// proxySection is the proxy of the active host, and the hosts reached without it once there is one.
func proxySection(cx *core.Scope, app *state.AppState) core.Node {
	field := func(cx *core.Scope, id string, of func(*protocol.ProxyConfig) *string, label func(*core.Scope) string, placeholder string) core.Node {
		saved := func(c protocol.DaemonConfig) string { return *of(&c.Proxy) }
		last := saved(app.DaemonConfig.GetUntracked())
		text := core.NewSignal(cx, last)
		// What the host saved replaces the field, also when it refused the address or took a password out of it; a change to anything else keeps what is being typed.
		cx.Effect(func() {
			if v := saved(app.DaemonConfig.Get()); v != last {
				last = v
				cx.Untrack(func() { text.Set(v) })
			}
		})
		save := func() {
			v := strings.TrimSpace(text.GetUntracked())
			text.Set(v)
			if v != saved(app.DaemonConfig.GetUntracked()) {
				app.UpdateDaemonConfig(func(c *protocol.DaemonConfig) { *of(&c.Proxy) = v }, nil)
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
			return motion.FormSection{Children: []core.Node{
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
			}}
		},
	}
}
