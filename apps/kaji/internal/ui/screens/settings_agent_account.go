package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// agentAccountForm adds a further account of the agent id, which becomes a provider of its own; added gets that provider.
func agentAccountForm(cx *core.Scope, app *state.AppState, id string, busy *core.Signal[string], failed, added func(string)) core.Node {
	name := core.NewSignal(cx, "")
	add := func() {
		busy.Set("account")
		failed("")
		app.AddProviderAccount(id, strings.TrimSpace(name.GetUntracked()), func(provider string, err error) {
			busy.Set("")
			if err != nil {
				failed(err.Error())
				return
			}
			name.Set("")
			added(provider)
		})
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.AgentAccountAnother(cx) },
		Children: []core.Node{
			motion.FormRow{
				TitleFunc:  func() string { return locales.AgentAccountName(cx) },
				DetailFunc: func() string { return locales.AgentAccountHint(cx) },
				Control: core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.View{
							StyleFunc: fieldWidth(cx, 160),
							Children: []core.Node{motion.Input{
								TestID:    "agent-account-name",
								Value:     name.Get,
								OnChange:  name.Set,
								LabelFunc: func() string { return locales.AgentAccountName(cx) },
							}},
						},
						motion.Action{
							TestID:   "agent-account-add",
							TextFunc: func() string { return locales.AgentAccountAdd(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return busy.Get() != "" || strings.TrimSpace(name.Get()) == "" },
							OnPress:  add,
						},
					},
				},
			},
		},
	}
}

// agentAccount shows where the account of the provider p is and signs in to it.
func agentAccount(cx *core.Scope, app *state.AppState, p protocol.ProviderSnapshotEntry, busy *core.Signal[string], begin func(string), failed func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	refresh := func() {
		busy.Set("refresh")
		app.RefreshProviderCatalog(p.Provider, func(err error) {
			busy.Set("")
			if err != nil {
				failed(err.Error())
			}
		})
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.AgentAccount(cx) },
		Children: []core.Node{
			motion.FormRow{
				TitleFunc: func() string { return locales.AgentAccountFolder(cx) },
				Control:   core.View{TestID: "agent-account-folder", Children: []core.Node{theme.Textf(func() string { return p.AccountDir }, 13, ui.Regular, colors.Muted)}},
			},
			core.View{
				Style: core.Style{Padding: core.All(12)},
				Children: []core.Node{AgentLogin(cx, app, p, func(on bool) {
					if on {
						begin("sign-in")
					} else {
						busy.Set("")
					}
				}, func() bool { return busy.Get() != "" }, func() { failed("") }, refresh)},
			},
		},
	}
}
