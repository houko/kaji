//go:build !js

package main

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// These tests start real daemons. Without these switches they would probe the coding agent CLIs installed on this machine for their model catalogs, and pick one of them to name workspaces and sessions.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	os.Exit(m.Run())
}
