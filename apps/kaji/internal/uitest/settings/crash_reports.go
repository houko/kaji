//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/errtrack"
)

// SettingsCrashReports: crash reports are off until the user turns them on, the switch turns them off again, and errtrack.EnvVar holds them off.
func SettingsCrashReports(t *testing.T) {
	if !errtrack.Supported {
		t.Skip("only the desktop app sends crash reports")
	}
	const toggle = "id:settings-crash-reports-switch"
	app, st := startSettingsApp(t, 1280, 820, nil)
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Post(func() { st.OpenSetting("general.crash-reports") })
	app.WaitFor("id:settings-page-general >> "+toggle, 3*time.Second)
	if app.Find(toggle).Props.Checked {
		t.Fatal("crash reports are on before the user turned them on")
	}
	app.Advance(1500 * time.Millisecond)
	app.Settle()
	app.Screenshot("settings/crash-reports")
	for _, want := range []bool{true, false} {
		app.Press(toggle)
		app.WaitUntil(3*time.Second, func() bool { return app.Find(toggle).Props.Checked == want })
	}

	t.Setenv(errtrack.EnvVar, "off")
	app, st = startSettingsApp(t, 1280, 820, map[string]string{"kaji.crashReportsSince": `{"version":0,"value":1766534400000}`})
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Post(func() { st.OpenSetting("general.crash-reports") })
	app.WaitFor("id:settings-page-general >> "+toggle, 3*time.Second)
	if app.Find(toggle).Props.Checked || app.Enabled(toggle) {
		t.Fatalf("%s=off leaves the switch on or usable", errtrack.EnvVar)
	}
}
