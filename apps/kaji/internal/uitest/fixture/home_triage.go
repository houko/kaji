//go:build !js

package fixture

import (
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// OpenOtherLocation opens the New Workspace dialog the way workspace.new leads to it: mod+n goes to Home, whose project menu ends with Other location.
func OpenOtherLocation(app *nsgotest.App) {
	app.Key("mod+n")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:home-project")
	app.Press("id:home-project-other")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
}
