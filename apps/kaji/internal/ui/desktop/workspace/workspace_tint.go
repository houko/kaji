package workspace

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// headerTint is the open workspace's tint, its own or its project's, "" for none (Amp: a thread's colour tints its title bar).
func headerTint(app *state.AppState) func() string {
	return func() string {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.WorkspaceTint(*ws)
		}
		return ""
	}
}
