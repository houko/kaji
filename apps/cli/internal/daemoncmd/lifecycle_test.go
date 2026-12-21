//go:build !js

package daemoncmd

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

func TestDiffConfigPaths(t *testing.T) {
	before := config.DefaultConfig()
	after := before
	after.RelayEnabled = !before.RelayEnabled
	after.ListenAddr = "127.0.0.1:7777"
	after.PasswordHash = "changed"
	applied, restart := diffConfigPaths(before, after)
	if !reflect.DeepEqual(applied, []string{"relay_enabled"}) {
		t.Fatalf("applied = %v", applied)
	}
	if !reflect.DeepEqual(restart, []string{"listen_addr"}) {
		t.Fatalf("restart = %v", restart)
	}
	if a, r := diffConfigPaths(before, before); len(a)+len(r) != 0 {
		t.Fatalf("identical configs reported changes: %v %v", a, r)
	}
}
