//go:build !js && !ios && !android

package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

func TestRestoreIgnoresSupersededDaemons(t *testing.T) {
	old := devrelease.DaemonTarget{Binary: "old", Version: "0.1.0"}
	local := devrelease.DaemonTarget{ID: "local", Version: "0.1.0.5-dev.3"}
	u := &LocalUpdate{appVersion: "0.1.0.4", DaemonSelected: devrelease.DaemonSelection{Current: local, Previous: old}}
	if !u.DaemonPinned() || u.PreviousDaemon() != (devrelease.DaemonTarget{}) {
		t.Errorf("newer local build over an old one: pinned %v, previous %+v", u.DaemonPinned(), u.PreviousDaemon())
	}
	u.DaemonSelected = devrelease.DaemonSelection{Current: old, Previous: local}
	if u.DaemonPinned() || u.PreviousDaemon() != local {
		t.Errorf("old build over a newer local one: pinned %v, previous %+v", u.DaemonPinned(), u.PreviousDaemon())
	}
	u.DaemonSelected = devrelease.DaemonSelection{}
	if u.DaemonPinned() {
		t.Error("nothing selected counts as pinned")
	}
}
