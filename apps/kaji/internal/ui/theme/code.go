package theme

import (
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// CodeText is a text view's StyleOf that shows its code, blocks and code within text, in the code font of the settings.
func CodeText(app *state.AppState) func(textview.Part) core.Style {
	return func(p textview.Part) core.Style {
		if p == textview.PartCode || p == textview.PartCodeBlockCode {
			return core.Style{FontFamily: app.CodeFamily()}
		}
		return core.Style{}
	}
}
