package screens

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsSessionTools controls which Kaji MCP tools the host's daemon gives the sessions it launches.
func settingsSessionTools(cx *core.Scope, app *state.AppState) core.Node {
	update := func(fn func(*protocol.DaemonConfig)) {
		if app.Client() == nil {
			return
		}
		app.UpdateDaemonConfig(fn, nil)
	}

	toolsOff := func() bool { return !app.DaemonConfig.Get().InjectKajiTools }
	groupRow := func(group string, title, detail func() string) core.Node {
		return settingItem(cx, app, "session-tools.group-"+group, motion.FormRow{
			TitleFunc:  title,
			DetailFunc: detail,
			Disabled:   toolsOff,
			Control: motion.Switch{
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

	return hostSettings(cx, app, motion.FormSection{
		TitleFunc: sectionTitle(cx, locales.SettingsSessionTools),
		Children: []core.Node{
			settingItem(cx, app, "session-tools.enabled", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsKajiTools(cx) },
				DetailFunc: func() string { return locales.SettingsKajiToolsDesc(cx) },
				Control: motion.Switch{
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
			groupRow(protocol.KajiToolGroupComputer,
				func() string { return locales.SettingsToolGroupComputer(cx) }, nil),
			groupRow(protocol.KajiToolGroupVisuals,
				func() string { return locales.SettingsToolGroupVisuals(cx) },
				func() string { return locales.SettingsToolGroupVisualsDesc(cx) }),
		},
	})
}
