//go:build !js

package client_test

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("KAJI_DISABLE_DEFAULT_RELAY", "1")
	// Provider catalog discovery would otherwise probe the coding agent CLIs installed on this machine. Metadata generation (workspace and agent naming, diff file order, commit drafts) would otherwise pick a coding agent CLI installed on this machine in Automatic mode, as creating a workspace from a prompt names it.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	os.Exit(m.Run())
}
