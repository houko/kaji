//go:build !js

package main

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
)

// The shim gets a tool's own flags, which the command line must hand over unread.
func TestEveryAPIShimCommandPassesArguments(t *testing.T) {
	root := newRootCmd()
	root.SetArgs([]string{providers.EveryAPIShimCommand, t.TempDir(), "kaji-no-such-program", "--profile", "p", "--home", "x", "app-server"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "kaji-no-such-program") {
		t.Fatalf("err = %v, want the lookup of the program to fail", err)
	}
}
