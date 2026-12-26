package sidebar

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func UpdateShown(app *state.AppState) bool {
	return app.Lifecycle.Updates.Current.Get().Phase != "" && app.ActiveHostID.Get() == "local"
}
