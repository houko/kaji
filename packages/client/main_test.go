//go:build !js

package client_test

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// Metadata generation (workspace and agent naming, diff file order, commit drafts) would otherwise pick a coding agent CLI installed on this machine in Automatic mode, as creating a workspace from a prompt names it.
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	os.Exit(m.Run())
}
