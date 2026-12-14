//go:build !js

package fixture

import (
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// ShowToolPane shows a tool pane (terminal, editor, browser or scripts) from the workspace header's Tools menu, which also gives it a closable tab.
func ShowToolPane(app *nsgotest.App, kind string) {
	app.Press("id:ws-header-more")
	app.Press("id:ws-more-pane-" + kind)
}

// ToggleReviewSplit opens or closes Review beside the main view from the header's ⧉ menu.
func ToggleReviewSplit(app *nsgotest.App) {
	app.Press("id:btn-split-pane")
	app.Press("id:split-review")
}
