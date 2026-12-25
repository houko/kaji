//go:build !js

package projectcmd

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSelectPermissions(t *testing.T) {
	pending := []protocol.SessionPermissionRequest{{ID: "perm-aaaa"}, {ID: "perm-bbbb"}}
	if got, _ := selectPermissions(pending, "", false); len(got) != 2 {
		t.Fatal("no id should select all")
	}
	if got, err := selectPermissions(pending, "perm-b", false); err != nil || got[0].ID != "perm-bbbb" {
		t.Fatalf("prefix = %v %v", got, err)
	}
	if _, err := selectPermissions(pending, "perm-x", false); err == nil {
		t.Fatal("expected not found")
	}
}
