//go:build linux && !android

package remotedesktop

import (
	"image"
	"os"

	"github.com/go-vgo/robotgo/x11"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewBackend returns Linux's backend, robotgo's pure-Go X11 bindings over the session's X server. A Wayland session or a daemon started without DISPLAY has no screen it may capture.
func NewBackend() Backend { return x11Backend{} }

type x11Backend struct{}

func (x11Backend) Supported() (bool, string) {
	if os.Getenv("XDG_SESSION_TYPE") == "wayland" {
		return false, "Wayland sessions are not supported yet"
	}
	if os.Getenv("DISPLAY") == "" {
		return false, "the daemon has no X11 display (DISPLAY is not set)"
	}
	return true, ""
}

func (x11Backend) Displays() []protocol.RemoteDisplay {
	n := x11.DisplaysNum()
	out := make([]protocol.RemoteDisplay, 0, n)
	for i := range n {
		r := x11.GetScreenRect(i)
		out = append(out, protocol.RemoteDisplay{ID: i, X: r.X, Y: r.Y, Width: r.W, Height: r.H, Scale: 1, Primary: r.X == 0 && r.Y == 0})
	}
	return out
}

func (x11Backend) Capture(d protocol.RemoteDisplay) (*image.RGBA, error) {
	return x11.Capture(d.X, d.Y, d.Width, d.Height)
}

func (x11Backend) Cursor() (int, int) { return x11.Location() }

func (x11Backend) Permissions() (string, string) {
	return protocol.RemoteDesktopPermNotNeeded, protocol.RemoteDesktopPermNotNeeded
}

func (x11Backend) RequestGrant(string) error { return nil }

// MoveTo moves the pointer; X11 turns a move with a button down into a drag itself.
func (x11Backend) MoveTo(x, y int, _ string) error { return x11.Move(x, y) }

func (x11Backend) Button(button string, down bool) error {
	if down {
		return x11.MouseDown(robotgoButton(button))
	}
	return x11.MouseUp(robotgoButton(button))
}

func (x11Backend) Click(button string, clicks int) error {
	return x11.Click(robotgoButton(button), clicks > 1)
}

func (x11Backend) Scroll(dx, dy int) error { return x11.Scroll(-dx, -dy) }

func (x11Backend) Key(key string, modifiers []string, down, up bool) error {
	mods := robotgoModifiers(modifiers)
	switch {
	case down:
		return x11.KeyToggle(robotgoKey(key), append([]any{"down"}, mods...)...)
	case up:
		return x11.KeyToggle(robotgoKey(key), append([]any{"up"}, mods...)...)
	}
	return x11.KeyTap(robotgoKey(key), mods...)
}

func (x11Backend) Type(text string) error { return x11.TypeStr(text) }

func robotgoButton(b string) string {
	switch b {
	case protocol.RemoteButtonRight:
		return "right"
	case protocol.RemoteButtonMiddle:
		return "center"
	}
	return "left"
}
