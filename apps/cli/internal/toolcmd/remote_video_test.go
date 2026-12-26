//go:build (darwin && !ios) || (linux && !android) || windows

package toolcmd

import (
	"errors"
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-remote/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRemoteVideoReason(t *testing.T) {
	if got := remoteVideoReason(fmt.Errorf("serve: %w (refused)", server.ErrScreenSharingUnavailable)); got != protocol.RemoteDesktopNoScreenSharing {
		t.Errorf("a locked Mac without Screen Sharing says %q", got)
	}
	if got := remoteVideoReason(fmt.Errorf("%w: no free encoder session", server.ErrEncoder)); got != protocol.RemoteDesktopNoEncoder {
		t.Errorf("an encoder that failed says %q", got)
	}
	if got := remoteVideoReason(errors.Join(errors.New("no portal"), errors.New("no X11"))); got != "no portal; no X11" {
		t.Errorf("two lines became %q", got)
	}
}
