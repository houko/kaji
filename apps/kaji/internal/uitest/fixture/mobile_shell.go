//go:build !js

package fixture

import (
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TabSelected fails the test unless the tab bar selects tab.
func TabSelected(t *testing.T, app *nsgotest.App, tab string) {
	t.Helper()
	i := map[string]int{"tab-home": 0, "tab-spaces": 1, "tab-bots": 2, "tab-settings": 3}[tab]
	app.WaitUntil(3*time.Second, func() bool { return app.Find(MobileTabSelector(i)).Props.Selected })
}

// MobileTabSelector names tab i of the phone's tab bar in the field radio.
func MobileTabSelector(i int) string { return "id:tab-bar >> role:tab >> nth=" + strconv.Itoa(i) }

// PressMobileTab picks tab i of the phone's tab bar using the same controls on all targets.
func PressMobileTab(app *nsgotest.App, i int) {
	app.Press(MobileTabSelector(i))
}
