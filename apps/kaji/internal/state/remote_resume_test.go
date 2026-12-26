package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLostStream(t *testing.T) {
	for _, reason := range []string{"", client.RemoteDesktopConnectionLost, protocol.RemoteDesktopViewerSilent, protocol.RemoteDesktopRestarts} {
		if !lostStream(reason) {
			t.Errorf("%q ends the view instead of having it connect again", reason)
		}
	}
	for _, reason := range []string{"remote control was ended on this computer", protocol.RemoteDesktopNoScreenSharing, protocol.RemoteDesktopNoEncoder} {
		if lostStream(reason) {
			t.Errorf("the view connects again after %q", reason)
		}
	}
}
