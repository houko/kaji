package screens

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// autoCompactThresholdChoices are the daemon-wide auto-compact thresholds settings offers, within protocol's 50 to 95 percent.
var autoCompactThresholdChoices = []int{50, 60, 70, 75, 80, 85, 90, 95}

// settingsAutoCompact edits the daemon's auto-compact default: whether sessions compact their context natively once a finished turn reaches the threshold, the threshold, and the instructions every automatic compaction gets. Each session can override it from the chat header.
func settingsAutoCompact(cx *core.Scope, app *state.AppState) core.Node {
	cfg := func() protocol.AutoCompactConfig { return app.DaemonConfig.Get().AutoCompact }
	instructions := newHostField(cx, app, func() string { return cfg().Instructions })
	saveInstructions := func() {
		if text, changed := instructions.Edit(); changed {
			app.EditAutoCompact(func(c *protocol.AutoCompactConfig) { c.Instructions = text }, func(protocol.DaemonConfig) { instructions.Saved(text) })
		}
	}
	options := make([]ui.Option[int], 0, len(autoCompactThresholdChoices))
	for _, p := range autoCompactThresholdChoices {
		options = append(options, ui.Option[int]{Value: p, Label: strconv.Itoa(p) + "%"})
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.AutoCompactMenu(cx) },
		Children: []core.Node{
			settingItem(cx, app, "auto-compact.enabled", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsAutoCompact(cx) },
				DetailFunc: func() string { return locales.SettingsAutoCompactDetail(cx) },
				Control: motion.Switch{
					TestID:   "settings-auto-compact-switch",
					Checked:  func() bool { return cfg().Enabled },
					OnChange: func(v bool) { app.EditAutoCompact(func(c *protocol.AutoCompactConfig) { c.Enabled = v }, nil) },
				},
			}),
			settingItem(cx, app, "auto-compact.threshold", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsAutoCompactThreshold(cx) },
				Control: motion.Select[int]{
					TestID:   "settings-auto-compact-threshold",
					Value:    func() int { return cfg().Threshold() },
					Options:  options,
					Disabled: func() bool { return !cfg().Enabled },
					OnChange: func(v int) { app.EditAutoCompact(func(c *protocol.AutoCompactConfig) { c.ThresholdPercent = v }, nil) },
				},
			}),
			settingItem(cx, app, "auto-compact.instructions", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsAutoCompactInstructions(cx) },
				Control: motion.Input{
					TestID:          "settings-auto-compact-instructions",
					Value:           instructions.Get,
					OnChange:        instructions.Set,
					OnBlur:          saveInstructions,
					OnSubmit:        func(string) { saveInstructions() },
					PlaceholderFunc: func() string { return locales.SettingsAutoCompactInstructionsPlaceholder(cx) },
					LabelFunc:       func() string { return locales.SettingsAutoCompactInstructions(cx) },
					StyleFunc:       fieldWidth(cx, 260),
				},
			}),
		},
	}
}
