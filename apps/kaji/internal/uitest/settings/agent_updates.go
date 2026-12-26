//go:build !js

package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentUpdates opens the agents, which looks for newer versions by itself, and updates the outdated ones with one press: the one whose updater works is current afterwards, and the one whose updater fails says so and stays.
func AgentUpdates(t *testing.T) {
	// Each fake is OMP at 1.0.0 with 2.0.0 out; the second one's updater fails.
	fake := func(update string) string {
		dir := t.TempDir()
		script := `#!/bin/sh
here=$(dirname "$0")
v=$(cat "$here/version")
case "$*" in
"--version") echo "omp $v" ;;
"update --check") if [ "$v" = 2.0.0 ]; then echo "Already up to date"; else echo "New version available: 2.0.0"; fi ;;
"update") ` + update + ` ;;
*) exit 1 ;;
esac
`
		for name, text := range map[string]string{"omp": script, "version": "1.0.0"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return filepath.Join(dir, "omp")
	}
	good, bad := fake(`sleep 1; printf 2.0.0 > "$here/version"`), fake("exit 3")
	// Only the fakes are installed.
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("HOME", t.TempDir())
	// CI holds back everything that asks agents something by itself, which this looks for.
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "")
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = map[string]protocol.ProviderUserConf{
		"omp":     {BinaryPath: good},
		"omp-lab": {Extends: "omp", Label: "OMP lab", BinaryPath: bad},
	}
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"}, nsgotest.Size(1100, 820))
	app.WaitFor("id:home-surface", 10*time.Second)
	fixture.OpenSettingsSection(app, state.SettingsProviders)
	app.WaitFor("id:agent-updates >> text:2 agents have a newer version", 20*time.Second)
	app.Settle()
	app.Screenshot("agent-updates/outdated")
	app.Press("id:agent-updates-run")
	app.WaitFor("id:agent-updates >> text:/^Updating /", 5*time.Second)
	app.Screenshot("agent-updates/updating")
	app.WaitFor("text:/^Updated: /", 20*time.Second)
	app.WaitFor("text:/omp-lab.*exit status 3/", 5*time.Second)
	app.WaitFor("id:agent-updates >> text:1 agent has a newer version", 10*time.Second)
	app.Settle()
	app.Screenshot("agent-updates/done")
}
