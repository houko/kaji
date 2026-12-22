//go:build !js

package main

import (
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("KAJI_DISABLE_DEFAULT_RELAY", "1")
	// Test daemons list providers, which would start catalog probes of every coding agent CLI installed on this machine (`opencode serve`, `codex app-server`, ...). Tests that need discovery run it explicitly.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	// Metadata generation (workspace and agent naming, diff file order, commit drafts) would otherwise pick a coding agent CLI installed on this machine in Automatic mode. Tests that exercise it configure a fake provider as a Manual list.
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	nsgotest.Main(m)
}
