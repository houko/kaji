//go:build !js

package fixture

import (
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
)

// SelectSettingsSection follows the same disclosure and selection steps on desktop and phone.
func SelectSettingsSection(app *nsgotest.App, id string) {
	row := "id:settings-nav-" + id
	for _, sec := range state.SettingsSections {
		if sec.ID != id || sec.Group == "" || sec.Group == state.SettingsGroupGeneral {
			continue
		}
		group := "id:settings-group-" + string(sec.Group)
		app.WaitFor(group, 5*time.Second)
		if len(app.QueryMounted(row)) == 0 {
			app.ScrollIntoView(group)
			app.Press(group)
		}
		break
	}
	app.WaitFor(row, 5*time.Second)
	app.ScrollIntoView(row)
	app.Press(row)
}

// OpenSettingsSection goes to Settings from the sidebar and shows the section with the id (state.SettingsSections).
func OpenSettingsSection(app *nsgotest.App, id string) {
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	SelectSettingsSection(app, id)
	app.WaitFor("id:settings-page-"+id, 3*time.Second)
}
