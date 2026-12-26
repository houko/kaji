package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// CurrentRecap is the recap of the selected session, "" while it has none (tracked).
func CurrentRecap(app *state.AppState) string {
	if ag := app.SelectedSession(); ag != nil {
		if r := ag.CurrentRecap(); r != nil {
			return r.Text
		}
	}
	return ""
}

// RecapAsk is what the user wanted from the selected session, as its recap says it, "" when it does not (tracked).
func RecapAsk(cx *core.Scope, app *state.AppState) string {
	if ag := app.SelectedSession(); ag != nil {
		if r := ag.CurrentRecap(); r != nil && r.Ask != "" {
			return locales.SessionRecapAsk(cx, r.Ask)
		}
	}
	return ""
}
