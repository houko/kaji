package modals

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func onboardingAgentSetup(cx *core.Scope, app *state.AppState, id string, busy *core.Signal[bool], manage func()) core.Node {
	colors := ui.ColorsOf(cx)
	cl := app.Client()
	ctx := cx.Context()
	current := func() protocol.ProviderSnapshotEntry {
		if p := app.ProviderByID(id); p != nil {
			return *p
		}
		return protocol.ProviderSnapshotEntry{Provider: id}
	}
	ready := func() bool { p := current(); return p.Enabled && p.Status == protocol.ProviderStatusReady }
	available := func() bool {
		return cl != nil && app.Client() == cl && app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage)
	}
	disabled := func() bool { return busy.Get() || !available() }
	message := core.NewSignal(cx, "")
	success := core.NewSignal(cx, false)
	clearResult := func() { message.Set(""); success.Set(false) }
	// The initial inventory can still contain the built-in models while the daemon probes the CLI. Request the result once per ready transition, including after installation.
	catalogRequested := false
	cx.Effect(func() {
		if !ready() || !available() {
			catalogRequested = false
			return
		}
		if app.Home.Config.GetUntracked().Provider != id {
			app.Home.SetDefaultProvider(id)
		}
		if (id == "codex" || id == protocol.EveryAPICodexProviderID) && !catalogRequested {
			catalogRequested = true
			app.RefreshProviderCatalog(id, nil)
		}
	})
	missing := func() string {
		switch p := current(); {
		case p.IsKajiAgent():
			return locales.ShellAgentNoService(cx)
		case p.IsNSGoBot():
			return locales.ShellAgentNoBot(cx)
		}
		return locales.ShellAgentMissingPath(cx)
	}
	reload := func(install bool) {
		if disabled() {
			return
		}
		busy.Set(true)
		clearResult()
		go func() {
			op, cancel := context.WithTimeout(ctx, 135*time.Second)
			defer cancel()
			var installErr error
			if install {
				_, installErr = cl.InstallProvider(op, id)
			}
			entries, err := cl.ListProviders(op)
			cx.Post(func() {
				busy.Set(false)
				if !available() {
					return
				}
				if err == nil {
					app.Providers.Set(entries)
				}
				if installErr != nil {
					message.Set(locales.ShellAgentInstallFailed(cx))
				} else if err != nil || !ready() {
					message.Set(missing())
				}
			})
		}()
	}
	refresh := func() {
		if disabled() {
			return
		}
		clearResult()
		busy.Set(true)
		app.RefreshProviderCatalog(id, func(err error) {
			cx.Post(func() {
				busy.Set(false)
				if err != nil || current().CatalogError != "" {
					message.Set(locales.ShellAgentRefreshFailed(cx))
				}
			})
		})
	}
	model := func() string { return app.Home.Config.Get().Model }
	verify := func() {
		if disabled() || !ready() {
			return
		}
		selected := model()
		clearResult()
		busy.Set(true)
		go func() {
			op, cancel := context.WithTimeout(ctx, 70*time.Second)
			defer cancel()
			result, err := cl.VerifyProvider(op, id, selected)
			cx.Post(func() {
				busy.Set(false)
				if !available() || !ready() || model() != selected {
					return
				}
				switch {
				case err == nil && result.Connected:
					success.Set(true)
					message.Set(locales.ShellAgentConnected(cx))
				case result.Reason == protocol.VerifyUnavailable:
					message.Set(missing())
				case result.Reason == protocol.VerifyTimeout:
					message.Set(locales.ShellAgentTimeout(cx))
				case result.Reason == protocol.VerifyModel:
					message.Set(locales.ShellAgentModelMissing(cx))
				case result.Reason == protocol.VerifyUnexpected:
					message.Set(locales.ShellAgentUnexpected(cx))
				default:
					message.Set(locales.ShellAgentFailed(cx))
				}
			})
		}()
	}
	row := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8}
	return core.View{TestID: "onboarding-agent-setup", Style: core.Style{Gap: 14}, Children: []core.Node{
		core.View{Style: row, Children: []core.Node{
			motion.Badge{TextFunc: func() string { return formdata.ProviderStatusText(cx, current()) }},
			motion.Action{TestID: "onboarding-agent-recheck", Icon: lucide.RefreshCw, Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ExplorerRefresh(cx) }, Disabled: disabled, OnPress: func() { reload(false) }},
			motion.Action{TestID: "onboarding-agent-settings", Icon: lucide.Settings, Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ShellProviderSettings(cx) }, Disabled: disabled, OnPress: manage},
		}},
		core.Show{When: func() bool { return !current().Enabled }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "onboarding-agent-enable", TextFunc: func() string { return locales.ShellAgentEnable(cx) }, Disabled: disabled, OnPress: func() {
				app.SaveProviderConf(id, func(conf *protocol.ProviderUserConf) { conf.Disabled = false })
			}}
		}},
		core.Show{When: func() bool { return current().Enabled && !ready() && current().InstallCommand != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				theme.Textf(func() string { return current().InstallCommand }, 13, ui.Regular, colors.Text),
				motion.Action{TestID: "onboarding-agent-install", Icon: lucide.Download, TextFunc: func() string { return locales.CliInstall(cx) }, Variant: ui.ButtonPrimary, Disabled: disabled, Busy: busy.Get, OnPress: func() { reload(true) }},
			}}
		}},
		core.Show{When: ready, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				screens.AgentLogin(cx, app, current(), busy.Set, disabled, clearResult, refresh),
				core.View{Style: row, Children: []core.Node{
					motion.Select[string]{TestID: "onboarding-agent-model", LabelFunc: func() string { return locales.ComposerModel(cx) }, Value: model, Disabled: disabled,
						OptionsFunc: func() []ui.Option[string] {
							opts := []ui.Option[string]{{Value: "", Label: locales.ComposerModelDefault(cx), TestID: "onboarding-model-default"}}
							for _, m := range state.VisibleModels(current(), model()) {
								if m.ID == "" || !m.IsSelectable {
									continue
								}
								label := m.Label
								if label == "" {
									label = m.ID
								}
								opts = append(opts, ui.Option[string]{Value: m.ID, Label: label, TestID: "onboarding-model-" + m.ID})
							}
							return opts
						}, OnChange: func(m string) { clearResult(); app.Home.SetDefaultModel(m) }},
					motion.Action{TestID: "onboarding-agent-refresh-models", TextFunc: func() string { return locales.ProviderRefresh(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Disabled: disabled, OnPress: refresh},
				}},
				theme.Textf(func() string { return locales.ShellAgentVerifyCost(cx) }, 12, ui.Regular, colors.Muted),
				motion.Action{TestID: "onboarding-agent-verify", TextFunc: func() string { return locales.ShellAgentVerify(cx) }, Variant: ui.ButtonPrimary, Disabled: disabled, OnPress: verify},
			}}
		}},
		core.Show{When: busy.Get, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string { return locales.LocalChecking(cx) }, 12, ui.Regular, colors.Muted)
		}},
		core.Show{When: func() bool { return message.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			color := colors.Danger
			if success.Get() {
				color = colors.Accent
			}
			return core.View{TestID: "onboarding-agent-result", Children: []core.Node{theme.Textf(message.Get, 13, ui.Regular, color)}}
		}},
	}}
}
