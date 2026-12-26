//go:build !js

package settings

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SettingsSayWhatHappened removes things in Settings and hears about it: revoking access and removing a computer ask first, naming what goes, a refused removal is said, an update that worked does not look like one that failed, and the address of a speech service has room to be read.
func SettingsSayWhatHappened(t *testing.T) {
	// The CLI has a newer version, and its updater fails while the file "broken" lies beside it.
	bin := t.TempDir()
	broken := filepath.Join(bin, "broken")
	script := `#!/bin/sh
case "$*" in
"--version") echo "omp 1.0.0" ;;
"update --check") echo "New version available: 2.0.0" ;;
"update") if [ -e "$(dirname "$0")/broken" ]; then exit 3; fi ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "omp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// No SSH host answers.
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nexit 255\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")

	home, other := fixture.StartTestDaemon(t), fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, home)
	fixture.SetUpCompany(t, other)
	homeCl, otherCl := fixture.DialTestDaemon(t, home), fixture.DialTestDaemon(t, other)
	if _, err := homeCl.CreateMCPClient(t.Context(), protocol.CreateMCPClientRequest{Name: "Release agent"}); err != nil {
		t.Fatal(err)
	}
	outsideAgent := func() string {
		t.Helper()
		list, err := homeCl.ListPrincipals(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(list, func(p protocol.AccessPrincipal) bool { return p.Name == "Release agent" }); i >= 0 {
			return list[i].ID
		}
		return ""
	}
	if _, err := otherCl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "Backup Server", URL: home.WSURL()}); err != nil {
		t.Fatal(err)
	}

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: home.WSURL(), SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: st}
	}, fixture.FocusingViews(), nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.ReturningClientStorage())
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ConnStatus.Get() == "connected" })

	// Access goes only once the question naming its holder is answered.
	id := outsideAgent()
	fixture.OpenSettingsSection(app, state.SettingsAccess)
	app.WaitFor("id:access-revoke-"+id, 5*time.Second)
	app.ScrollIntoView("id:access-revoke-" + id)
	app.Press("id:access-revoke-" + id)
	app.WaitFor("id:access-revoke-ask >> text:Release agent", 3*time.Second)
	app.Settle()
	app.Screenshot("settings-say-what-happened/01-revoke-access")
	app.Press("id:access-revoke-ask-cancel")
	app.WaitForGone("id:access-revoke-ask", 3*time.Second)
	if outsideAgent() == "" || !app.Exists("id:access-revoke-"+id) {
		t.Fatal("cancelling took the access away")
	}
	app.Press("id:access-revoke-" + id)
	app.WaitFor("id:access-revoke-ask-go", 3*time.Second)
	app.Press("id:access-revoke-ask-go")
	app.WaitForGone("id:access-revoke-"+id, 5*time.Second)
	if outsideAgent() != "" {
		t.Fatal("the access still stands")
	}

	// The updater's answer is told apart from its error.
	color := func(text string) core.Color {
		t.Helper()
		sel := "id:provider-detail-dialog >> text:" + text
		app.WaitFor(sel, 15*time.Second)
		return core.Color(app.Find(sel).TextStyle.Color)
	}
	fixture.SelectSettingsSection(app, state.SettingsProviders)
	app.WaitFor("id:provider-detail-omp", 10*time.Second)
	app.ScrollIntoView("id:provider-detail-omp")
	app.Press("id:provider-detail-omp")
	app.WaitFor("id:provider-check-update-btn", 5*time.Second)
	app.Press("id:provider-check-update-btn")
	app.WaitFor("id:provider-update-btn", 15*time.Second)
	// The list of providers can tell of the new version before the answer to the check does, and until then the button is off.
	app.WaitUntil(15*time.Second, func() bool { return app.Enabled("id:provider-update-btn") })
	app.Settle()
	if err := os.WriteFile(broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	app.Press("id:provider-update-btn")
	failed := color("update omp: exit status 3")
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:provider-update-btn") })
	app.Press("id:provider-update-btn")
	if done := color("Up to date"); done == failed {
		t.Fatalf("a finished update has the color of a failed one, %v", done)
	}
	if app.Exists("id:provider-detail-dialog >> text:exit status 3") {
		t.Fatal("the error of the first try stands beside the result of the second")
	}
	app.Settle()
	app.Screenshot("settings-say-what-happened/02-updated")
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)

	// The address of a speech service has the width of its row.
	fixture.SelectSettingsSection(app, state.SettingsVoice)
	app.WaitFor("id:settings-voice-stt-endpoint", 5*time.Second)
	app.ScrollIntoView("id:settings-voice-stt-endpoint")
	app.Type("id:settings-voice-stt-endpoint", "https://speech.example.com/openai/v1/audio/transcriptions")
	if w := app.Find("id:settings-voice-stt-endpoint").Frame.Size.Width; w < 400 {
		t.Fatalf("the address has %v points", w)
	}
	app.Settle()
	app.Screenshot("settings-say-what-happened/03-voice")

	// A daemon that refuses says so.
	app.Post(st.OpenAddHost)
	fixture.PairLimitedDevice(t, app, other, "Build Server", fixture.StudioReaderPermissions)
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ActiveHostID.Get() != "local" && st.ConnStatus.Get() == "connected" })
	paired := fixture.ReadState(app, st.ActiveHostID.Get)
	fixture.SelectSettingsSection(app, state.SettingsTunnels)
	app.WaitFor("id:hub-host-row-Backup Server >> label:Delete", 10*time.Second)
	app.ScrollIntoView("id:hub-host-row-Backup Server >> label:Delete")
	fixture.ExpireToasts(app)
	app.Press("id:hub-host-row-Backup Server >> label:Delete")
	app.WaitFor("text:tunnel.manage", 5*time.Second)
	fixture.ExpireToasts(app)

	// A computer is forgotten only once the question is answered, and one reached over SSH was never paired.
	app.Post(func() {
		st.Hosts.Set(append(slices.Clone(st.Hosts.GetUntracked()), state.HostEntry{ID: "host-lab", Name: "Lab Server", URL: "ssh://lab.example.com", Transport: state.HostTransportSSH, SSHTarget: "lab.example.com"}))
	})
	fixture.SelectSettingsSection(app, state.SettingsHosts)
	app.WaitFor("id:host-remove-host-lab", 5*time.Second)
	app.ScrollIntoView("id:host-remove-host-lab")
	app.Press("id:host-remove-host-lab")
	app.WaitFor("id:host-remove-ask >> text:Lab Server", 3*time.Second)
	if app.Exists("id:host-remove-ask >> text:pair") {
		t.Fatal("the question about an SSH host speaks of pairing")
	}
	app.Press("id:host-remove-ask-cancel")
	app.WaitForGone("id:host-remove-ask", 3*time.Second)
	app.Press("id:host-remove-" + paired)
	app.WaitFor("id:host-remove-ask >> text:Build Server", 3*time.Second)
	app.WaitFor("id:host-remove-ask >> text:pair", 3*time.Second)
	// The list may change under the question.
	app.Post(func() { st.Hosts.Set(slices.Clone(st.Hosts.GetUntracked())) })
	app.Settle()
	app.Screenshot("settings-say-what-happened/04-remove-host")
	if !fixture.ReadState(app, func() bool { return len(st.Hosts.Get()) == 3 }) {
		t.Fatal("a computer went before the question was answered")
	}
	app.Press("id:host-remove-ask-go")
	app.WaitForGone("id:host-remove-"+paired, 5*time.Second)
	if !app.Exists("id:host-remove-host-lab") {
		t.Fatal("the other computer went too")
	}
}
