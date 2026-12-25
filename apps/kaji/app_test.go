//go:build !js

package main

import (
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) {
	// A test run from a Kaji session inherits the home of the daemon that serves it, which the CLI a test starts would then use.
	for _, name := range []string{"KAJI_HOME", "PASEO_HOME"} {
		_ = os.Unsetenv(name)
	}
	// Test daemons list providers, which would start catalog probes of every coding agent CLI installed on this machine (`opencode acp`, `codex app-server`, ...). Tests that need discovery run it explicitly.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	// Metadata generation (workspace and session naming, diff file order, commit drafts) would otherwise pick a coding agent CLI installed on this machine in Automatic mode. Tests that exercise it configure a fake provider as a Manual list.
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	nsgotest.Main(m)
}
