//go:build !js

package fixture

import (
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// ClosePalette leaves the command center with Escape, which first clears a query.
func ClosePalette(app *nsgotest.App) {
	for range 2 {
		if !app.Exists("id:command-center-palette") {
			return
		}
		app.Key("escape")
		app.Settle()
	}
	app.WaitForGone("id:command-center-palette", 3*time.Second)
}

// OpenPalette opens the command center with mod+k and types query into it.
func OpenPalette(app *nsgotest.App, query string) {
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	if query != "" {
		app.Type("id:command-center-palette >> role:textbox", query)
	}
}
