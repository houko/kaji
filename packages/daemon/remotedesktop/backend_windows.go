//go:build windows

package remotedesktop

import (
	"image"

	"github.com/go-vgo/robotgo/win"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewBackend returns Windows's backend, robotgo's pure-Go Win32 bindings. Windows asks for no grant, but captures nothing while the session is locked or on the secure desktop.
func NewBackend() Backend { return winBackend{} }

type winBackend struct{}

func (winBackend) Supported() (bool, string) { return true, "" }

func (winBackend) Displays() []protocol.RemoteDisplay {
	n := win.DisplaysNum()
	out := make([]protocol.RemoteDisplay, 0, n)
	for i := range n {
		r := win.GetScreenRect(i)
		out = append(out, protocol.RemoteDisplay{ID: i, X: r.X, Y: r.Y, Width: r.W, Height: r.H, Scale: 1, Primary: r.X == 0 && r.Y == 0})
	}
	return out
}

func (winBackend) Capture(d protocol.RemoteDisplay) (*image.RGBA, error) {
	return win.Capture(d.X, d.Y, d.Width, d.Height)
}

func (winBackend) Cursor() (int, int) { return win.Location() }

func (winBackend) Permissions() (string, string) {
	return protocol.RemoteDesktopPermNotNeeded, protocol.RemoteDesktopPermNotNeeded
}

func (winBackend) RequestGrant(string) error { return nil }

// MoveTo moves the pointer; Windows turns a move with a button down into a drag itself.
func (winBackend) MoveTo(x, y int, _ string) error { return win.Move(x, y) }

func (winBackend) Button(button string, down bool) error {
	if down {
		return win.MouseDown(robotgoButton(button))
	}
	return win.MouseUp(robotgoButton(button))
}

func (winBackend) Click(button string, clicks int) error {
	return win.Click(robotgoButton(button), clicks > 1)
}

func (winBackend) Scroll(dx, dy int) error { return win.Scroll(-dx, -dy) }

func (winBackend) Key(key string, modifiers []string, down, up bool) error {
	mods := robotgoModifiers(modifiers)
	switch {
	case down:
		return win.KeyToggle(robotgoKey(key), append([]any{"down"}, mods...)...)
	case up:
		return win.KeyToggle(robotgoKey(key), append([]any{"up"}, mods...)...)
	}
	return win.KeyTap(robotgoKey(key), mods...)
}

func (winBackend) Type(text string) error { return win.TypeStr(text) }

func robotgoButton(b string) string {
	switch b {
	case protocol.RemoteButtonRight:
		return "right"
	case protocol.RemoteButtonMiddle:
		return "center"
	}
	return "left"
}
