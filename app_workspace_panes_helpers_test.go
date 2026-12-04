//go:build !js

package main

import "github.com/nsgo-dev/nsgo/nsgotest"

// showToolPane shows a tool pane (terminal, editor, browser or scripts) from the workspace header's ⋯ menu, which also gives it a closable tab.
func showToolPane(app *nsgotest.App, kind string) {
	app.Press("id:ws-header-more")
	app.Press("id:ws-more-pane-" + kind)
}

// toggleReviewSplit opens or closes Review beside the main view from the header's ⧉ menu.
func toggleReviewSplit(app *nsgotest.App) {
	app.Press("id:btn-split-pane")
	app.Press("id:split-review")
}
