//go:build !js

package fixture

import (
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// ShowToolPane exercises the public document picker on desktop.
func ShowToolPane(app *nsgotest.App, kind string) {
	if !app.Exists("id:ws-new-tab") && app.Exists("id:atelier-details") {
		app.Press("id:atelier-details")
		app.WaitFor("id:ws-new-tab", 3*time.Second)
	}
	app.Press("id:ws-new-tab")
	app.WaitFor("id:ws-more-pane-"+kind, 3*time.Second)
	app.Press("id:ws-more-pane-" + kind)
}

// ShowDocument switches directly to an open document or opens it from the picker.
func ShowDocument(app *nsgotest.App, kind string) {
	if app.Exists("id:tab-" + kind) {
		app.Press("id:tab-" + kind)
	} else if kind == "chat" && app.Exists("id:pane-chat") {
		return
	} else {
		ShowToolPane(app, kind)
	}
}

func NewSessionDraft(app *nsgotest.App) {
	if app.Exists("id:ws-new-tab") {
		app.Press("id:ws-new-tab")
	}
	app.Press("id:btn-new-session")
}

// ToggleReviewSplit also works before Review has been opened.
func ToggleReviewSplit(app *nsgotest.App) {
	if app.Exists("id:tab-diff") {
		app.RightClick("id:tab-diff")
		app.Press("id:split-review")
	} else {
		app.Key("mod+\\")
	}
}
