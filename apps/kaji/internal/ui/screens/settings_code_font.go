package screens

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// HasCodeFonts reports whether the system tells its fonts to an app (tracked), as a computer's does and a phone's or a browser does not.
func HasCodeFonts(cx *core.Scope) bool {
	return cx.Env().Desktop() && cx.Env().OS() != core.OSWeb
}

// codeFontRow chooses the font of code among this computer's monospaced ones.
func codeFontRow(cx *core.Scope, app *state.AppState) core.Node {
	if !HasCodeFonts(cx) {
		return nil
	}
	fonts := core.NewSignalFunc(cx, []string(nil), slices.Equal)
	go func() {
		names := state.MonospacedFonts()
		cx.Post(func() { fonts.Set(names) })
	}()
	return settingItem(cx, app, "appearance.code-font", motion.FormRow{
		TitleFunc: func() string { return locales.SettingsCodeFont(cx) },
		Control: motion.Select[string]{
			TestID:     "settings-code-font",
			Searchable: true,
			Value:      app.CodeFont.Get,
			OnChange:   func(v string) { _ = app.CodeFont.Set(v) },
			OptionsFunc: func() []ui.Option[string] {
				opts := []ui.Option[string]{{Label: locales.TerminalFontSystem(cx)}}
				names := fonts.Get()
				// A chosen font stays in the list when it is not installed any more, or not listed yet.
				if chosen := app.CodeFont.Get(); chosen != "" && !slices.Contains(names, chosen) {
					opts = append(opts, ui.Option[string]{Value: chosen, Label: chosen})
				}
				for _, name := range names {
					opts = append(opts, ui.Option[string]{Value: name, Label: name})
				}
				return opts
			},
		},
	})
}
