//go:build !js

package server_test

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// Test daemons list providers, which would start catalog probes of every coding agent CLI installed on this machine (`opencode serve`, `codex app-server`, ...). Tests that need discovery run it explicitly.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	os.Exit(m.Run())
}
