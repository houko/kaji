package screens

import (
	"maps"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// nsgoBotConnectCommand prints a bot's access code on its own computer.
const nsgoBotConnectCommand = "~/.nsgo-bot/current/nsgo-bot-server connect"

// nsgoBotForm sets where an NSGo Bot is and the access code to it. The saved code never comes back from the daemon, so its field starts empty. It stays when the address changes, because the daemon gives it only to the bot whose certificate it names.
func nsgoBotForm(cx *core.Scope, app *state.AppState, id string, saving *core.Signal[string], failed func(string)) core.Node {
	saved := func() string {
		value, _ := app.DaemonConfig.Get().Providers[id].Options[protocol.NSGoBotOptionAddress].(string)
		return strings.TrimSpace(value)
	}
	hasCode := func() bool {
		p := app.ProviderByID(id)
		return p != nil && p.Status != protocol.ProviderStatusUnavailable
	}
	// Unset until the user edits the field, so a config read that lands while the form is open still shows.
	edit := core.NewSignal[*string](cx, nil)
	code := core.NewSignal(cx, "")
	address := func() string {
		if v := edit.Get(); v != nil {
			return *v
		}
		return saved()
	}
	save := func() {
		nextAddress, nextCode := strings.TrimSpace(core.Untracked(cx, address)), strings.TrimSpace(code.GetUntracked())
		failed("")
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
			cfg.Providers = maps.Clone(cfg.Providers)
			if cfg.Providers == nil {
				cfg.Providers = make(map[string]protocol.ProviderUserConf)
			}
			conf := cfg.Providers[id]
			conf.Options = maps.Clone(conf.Options)
			if conf.Options == nil {
				conf.Options = make(map[string]any)
			}
			conf.Options[protocol.NSGoBotOptionAddress] = nextAddress
			if nextCode != "" {
				conf.Env = map[string]string{protocol.NSGoBotAccessEnv: nextCode}
			}
			cfg.Providers[id] = conf
		}, func(protocol.DaemonConfig) {
			edit.Set(nil)
			code.Set("")
			saving.Set("refresh")
			app.RefreshProviderCatalog(id, func(err error) {
				saving.Set("")
				if err != nil {
					failed(err.Error())
				}
			})
		})
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.NsgoBotConnection(cx) },
		Children: []core.Node{
			motion.FormRow{
				TitleFunc: func() string { return locales.NsgoBotAddress(cx) },
				Control: core.View{
					StyleFunc: fieldWidth(cx, 260),
					Children: []core.Node{motion.Input{
						TestID:        "nsgo-bot-address",
						Value:         address,
						OnChange:      func(v string) { edit.Set(&v) },
						NoAutoCorrect: true,
						LabelFunc:     func() string { return locales.NsgoBotAddress(cx) },
					}},
				},
			},
			motion.FormRow{
				TitleFunc:  func() string { return locales.NsgoBotAccess(cx) },
				DetailFunc: func() string { return locales.NsgoBotAccessHint(cx, nsgoBotConnectCommand) },
				Control: core.View{
					StyleFunc: fieldWidth(cx, 260),
					Children: []core.Node{motion.Input{
						TestID:        "nsgo-bot-access",
						Value:         code.Get,
						OnChange:      code.Set,
						Masked:        true,
						NoAutoCorrect: true,
						PlaceholderFunc: func() string {
							if hasCode() {
								return locales.NsgoBotAccessKept(cx)
							}
							return ""
						},
						LabelFunc: func() string { return locales.NsgoBotAccess(cx) },
					}},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
				Children: []core.Node{motion.Action{
					TestID:   "nsgo-bot-save",
					TextFunc: func() string { return locales.ActionSave(cx) },
					Variant:  ui.ButtonPrimary,
					Size:     ui.SizeSmall,
					Disabled: func() bool {
						return saving.Get() != "" || strings.TrimSpace(address()) == "" || !hasCode() && strings.TrimSpace(code.Get()) == ""
					},
					OnPress: save,
				}},
			},
		},
	}
}
