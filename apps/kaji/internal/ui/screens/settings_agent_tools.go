package screens

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// settingsAgentTools controls which Kaji MCP tools the host's daemon gives the agents it launches.
func settingsAgentTools(cx *core.Scope, app *state.AppState) core.Node {
	update := func(fn func(*protocol.DaemonConfig)) {
		cl := app.Client()
		if cl == nil {
			return
		}
		cfg := app.DaemonConfig.GetUntracked()
		fn(&cfg)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if saved, err := cl.SetDaemonConfig(ctx, cfg); err == nil {
				app.Scope.Post(func() { app.DaemonConfig.Set(saved) })
			}
		}()
	}

	toolsOff := func() bool { return !app.DaemonConfig.Get().InjectKajiTools }
	groupRow := func(group string, title, detail func() string) core.Node {
		return settingItem(cx, app, "agent-tools.group-"+group, ui.FormRow{
			TitleFunc:  title,
			DetailFunc: detail,
			Disabled:   toolsOff,
			Control: ui.Switch{
				TestID:    "settings-tool-group-" + group,
				LabelFunc: title,
				Disabled:  toolsOff,
				Checked:   func() bool { return app.DaemonConfig.Get().KajiToolGroupEnabled(group) },
				OnChange: func(on bool) {
					update(func(cfg *protocol.DaemonConfig) {
						cfg.DisabledKajiToolGroups = slices.DeleteFunc(slices.Clone(cfg.DisabledKajiToolGroups), func(g string) bool { return g == group })
						if !on {
							cfg.DisabledKajiToolGroups = append(cfg.DisabledKajiToolGroups, group)
						}
					})
				},
			},
		})
	}

	return ui.FormSection{
		TitleFunc: func() string { return locales.SettingsAgentTools(cx) },
		Children: []core.Node{
			settingItem(cx, app, "agent-tools.enabled", ui.FormRow{
				TitleFunc:  func() string { return locales.SettingsKajiTools(cx) },
				DetailFunc: func() string { return locales.SettingsKajiToolsDesc(cx) },
				Control: ui.Switch{
					TestID:    "settings-kaji-tools-switch",
					LabelFunc: func() string { return locales.SettingsKajiTools(cx) },
					Checked:   func() bool { return app.DaemonConfig.Get().InjectKajiTools },
					OnChange: func(on bool) {
						update(func(cfg *protocol.DaemonConfig) { cfg.InjectKajiTools = on })
					},
				},
			}),
			groupRow(protocol.KajiToolGroupOrchestration,
				func() string { return locales.SettingsToolGroupOrchestration(cx) },
				func() string { return locales.SettingsToolGroupOrchestrationDesc(cx) }),
			groupRow(protocol.KajiToolGroupWorkspace,
				func() string { return locales.SettingsToolGroupWorkspace(cx) },
				func() string { return locales.SettingsToolGroupWorkspaceDesc(cx) }),
			groupRow(protocol.KajiToolGroupSchedules,
				func() string { return locales.SettingsToolGroupSchedules(cx) }, nil),
			groupRow(protocol.KajiToolGroupPullRequests,
				func() string { return locales.SettingsToolGroupPullRequests(cx) }, nil),
			groupRow(protocol.KajiToolGroupBrowser,
				func() string { return locales.SettingsToolGroupBrowser(cx) }, nil),
			groupRow(protocol.KajiToolGroupVisuals,
				func() string { return locales.SettingsToolGroupVisuals(cx) },
				func() string { return locales.SettingsToolGroupVisualsDesc(cx) }),
		},
	}
}
