package reviewdata

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestToolPictureSize(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		want          core.Points
	}{
		{"a screen", 1280, 800, 153.6},
		{"a phone", 390, 780, 48},
		{"a long page", 1000, 9000, 48},
		{"a wide strip", 4000, 200, 240},
		{"unknown", 0, 0, 128},
	} {
		if got := toolPictureSize(protocol.ToolPicture{Width: tc.width, Height: tc.height}); got.Height != toolPictureHeight || got.Width < tc.want-0.01 || got.Width > tc.want+0.01 {
			t.Errorf("%s stands %vx%v, want %v wide", tc.name, got.Width, got.Height, tc.want)
		}
	}
}
