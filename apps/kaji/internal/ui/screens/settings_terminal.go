package screens

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// settingsTerminal is how terminals look on this computer, which another terminal app's config can fill in.
func settingsTerminal(cx *core.Scope, app *state.AppState) core.Node {
	look := app.TerminalLook.Get
	names := terminal.GhosttyThemes()
	themeRow := func(id, testID string, title func(*core.Scope) string, value func() string, set func(*state.TerminalLook, string)) core.Node {
		return settingItem(cx, app, id, motion.FormRow{
			TitleFunc: func() string { return title(cx) },
			Control: motion.Select[string]{
				TestID:     testID,
				Searchable: true,
				Value:      value,
				OnChange:   func(v string) { app.UpdateTerminalLook(func(l *state.TerminalLook) { set(l, v) }) },
				OptionsFunc: func() []ui.Option[string] {
					opts := make([]ui.Option[string], 0, len(names)+1)
					opts = append(opts, ui.Option[string]{Label: locales.TerminalThemeKaji(cx)})
					for _, n := range names {
						opts = append(opts, ui.Option[string]{Value: n, Label: n})
					}
					return opts
				},
			},
		})
	}
	rows := []core.Node{
		settingItem(cx, app, "terminal.font", motion.FormRow{
			TitleFunc: func() string { return locales.TerminalFont(cx) },
			Control: core.View{
				StyleFunc: fieldWidth(cx, 220),
				Children: []core.Node{motion.Input{
					TestID:        "settings-terminal-font",
					Value:         func() string { return look().Font },
					OnChange:      func(v string) { app.UpdateTerminalLook(func(l *state.TerminalLook) { l.Font = v }) },
					NoAutoCorrect: true,
					// Without a font of its own a terminal takes the code font.
					PlaceholderFunc: func() string {
						if name := app.CodeFont.Get(); name != "" {
							return name
						}
						return locales.TerminalFontSystem(cx)
					},
					LabelFunc: func() string { return locales.TerminalFont(cx) },
				}},
			},
		}),
		settingItem(cx, app, "terminal.font-size", motion.FormRow{
			TitleFunc: func() string { return locales.TerminalFontSize(cx) },
			Control: motion.Select[float64]{
				TestID:      "settings-terminal-font-size",
				Value:       func() float64 { return look().Size },
				OnChange:    func(v float64) { app.UpdateTerminalLook(func(l *state.TerminalLook) { l.Size = v }) },
				OptionsFunc: func() []ui.Option[float64] { return terminalFontSizes(cx, look().Size) },
			},
		}),
		themeRow("terminal.dark-theme", "settings-terminal-dark-theme", locales.TerminalDarkTheme, func() string { return look().DarkTheme }, func(l *state.TerminalLook, v string) { l.DarkTheme = v }),
		themeRow("terminal.light-theme", "settings-terminal-light-theme", locales.TerminalLightTheme, func() string { return look().LightTheme }, func(l *state.TerminalLook, v string) { l.LightTheme = v }),
		settingItem(cx, app, "terminal.contrast", motion.FormRow{
			TitleFunc: func() string { return locales.TerminalContrast(cx) },
			Control: motion.Select[float64]{
				TestID:      "settings-terminal-contrast",
				Value:       func() float64 { return look().Contrast },
				OnChange:    func(v float64) { app.UpdateTerminalLook(func(l *state.TerminalLook) { l.Contrast = v }) },
				OptionsFunc: func() []ui.Option[float64] { return terminalContrasts(cx, look().Contrast) },
			},
		}),
		settingItem(cx, app, "terminal.cursor", motion.FormRow{
			TitleFunc: func() string { return locales.TerminalCursor(cx) },
			Control: motion.Select[string]{
				TestID: "settings-terminal-cursor",
				Value: func() string {
					if c := look().Cursor; c != "" {
						return c
					}
					return state.TerminalCursorBlock
				},
				OnChange: func(v string) { app.UpdateTerminalLook(func(l *state.TerminalLook) { l.Cursor = v }) },
				OptionsFunc: func() []ui.Option[string] {
					return []ui.Option[string]{
						{Value: state.TerminalCursorBlock, Label: locales.TerminalCursorBlock(cx)},
						{Value: state.TerminalCursorBar, Label: locales.TerminalCursorBar(cx)},
						{Value: state.TerminalCursorUnderline, Label: locales.TerminalCursorUnderline(cx)},
					}
				},
			},
		}),
		settingItem(cx, app, "terminal.cursor-blink", motion.FormRow{
			TitleFunc: func() string { return locales.TerminalCursorBlink(cx) },
			Control: motion.Switch{
				TestID:    "settings-terminal-cursor-blink",
				LabelFunc: func() string { return locales.TerminalCursorBlink(cx) },
				Checked:   func() bool { return !look().SteadyCursor },
				OnChange:  func(on bool) { app.UpdateTerminalLook(func(l *state.TerminalLook) { l.SteadyCursor = !on }) },
			},
		}),
	}
	if apps := state.TerminalApps(); len(apps) > 0 {
		buttons := make([]core.Node, len(apps))
		for i, a := range apps {
			buttons[i] = motion.Action{
				TestID:  "settings-terminal-import-" + a.ID,
				Text:    a.Name,
				Variant: ui.ButtonOutline,
				OnPress: func() {
					if err := app.ImportTerminalLook(a.ID); err != nil {
						app.NotifyError(locales.TerminalImportFailed(cx, a.Name, err.Error()))
						return
					}
					app.NotifyInfo(locales.TerminalImported(cx, a.Name))
				},
			}
		}
		rows = append(rows, settingItem(cx, app, "terminal.import", motion.FormRow{
			TitleFunc:  func() string { return locales.TerminalImport(cx) },
			DetailFunc: func() string { return locales.TerminalImportDetail(cx) },
			Control:    core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: buttons},
		}))
	}
	return motion.FormSection{TitleFunc: func() string { return locales.PaneTerminal(cx) }, Children: rows}
}

// terminalFontSizes are the sizes to choose from, with current among them, which an imported config may set to any.
func terminalFontSizes(cx *core.Scope, current float64) []ui.Option[float64] {
	sizes := []float64{10, 11, 12, 13, 14, 15, 16, 18, 20, 24}
	if i, ok := slices.BinarySearch(sizes, current); !ok && current > 0 {
		sizes = slices.Insert(sizes, i, current)
	}
	opts := []ui.Option[float64]{{Label: locales.TerminalFontSizeCode(cx)}}
	for _, n := range sizes {
		opts = append(opts, ui.Option[float64]{Value: n, Label: strconv.FormatFloat(n, 'g', -1, 64) + " pt"})
	}
	return opts
}

// terminalContrasts are the ratios that the accessibility guidelines ask of large text, of text and of text for low vision, with current among them, which an imported config may set to any.
func terminalContrasts(cx *core.Scope, current float64) []ui.Option[float64] {
	ratios := []float64{3, 4.5, 7}
	if i, ok := slices.BinarySearch(ratios, current); !ok && current > 0 {
		ratios = slices.Insert(ratios, i, current)
	}
	opts := []ui.Option[float64]{{Label: locales.TerminalContrastOff(cx)}}
	for _, n := range ratios {
		opts = append(opts, ui.Option[float64]{Value: n, Label: strconv.FormatFloat(n, 'g', -1, 64) + ":1"})
	}
	return opts
}
