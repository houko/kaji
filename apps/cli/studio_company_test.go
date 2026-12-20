//go:build !js

package main

import "testing"

func TestStudioCommandsRegistered(t *testing.T) {
	root := newStudioCmd()
	for _, name := range []string{"deliver", "status", "order", "ls", "control", "operations"} {
		if cmd, _, err := root.Find([]string{name}); err != nil || cmd.Name() != name {
			t.Fatalf("missing studio %s: %v", name, err)
		}
	}
}
