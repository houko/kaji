//go:build darwin && !ios

package remotedesktop

import (
	"context"
	"fmt"
	"image"
	"os/exec"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/go-vgo/robotgo/darwin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewBackend returns macOS's backend: robotgo's pure-Go CoreGraphics bindings for capture and input, and the two CoreGraphics calls they lack (the Screen Recording grant and drag events) through purego, so the daemon still builds without cgo.
func NewBackend() Backend { return &macBackend{} }

type macBackend struct{}

// openSettingsTimeout bounds opening System Settings, which returns before its window shows.
const openSettingsTimeout = 10 * time.Second

type cgPoint struct{ X, Y float64 }

var cg struct {
	once        sync.Once
	ok          bool
	preflight   func() bool
	request     func() bool
	createMouse func(source uintptr, typ uint32, p cgPoint, button uint32) uintptr
	post        func(tap uint32, event uintptr)
	release     func(cf uintptr)
}

func loadCG() bool {
	cg.once.Do(func() {
		lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&cg.preflight, lib, "CGPreflightScreenCaptureAccess")
		purego.RegisterLibFunc(&cg.request, lib, "CGRequestScreenCaptureAccess")
		purego.RegisterLibFunc(&cg.createMouse, lib, "CGEventCreateMouseEvent")
		purego.RegisterLibFunc(&cg.post, lib, "CGEventPost")
		purego.RegisterLibFunc(&cg.release, cf, "CFRelease")
		cg.ok = true
	})
	return cg.ok
}

func (*macBackend) Supported() (bool, string) {
	if !loadCG() {
		return false, "CoreGraphics is unavailable"
	}
	return true, ""
}

func (*macBackend) Displays() []protocol.RemoteDisplay {
	n := darwin.DisplaysNum()
	out := make([]protocol.RemoteDisplay, 0, n)
	for i := range n {
		r := darwin.GetScreenRect(i)
		out = append(out, protocol.RemoteDisplay{ID: i, X: r.X, Y: r.Y, Width: r.W, Height: r.H, Scale: darwin.ScaleF(i), Primary: r.X == 0 && r.Y == 0})
	}
	return out
}

func (*macBackend) Capture(d protocol.RemoteDisplay) (*image.RGBA, error) {
	// The rectangle is the display's own, in points from its corner.
	return darwin.Capture(0, 0, d.Width, d.Height, d.ID)
}

func (*macBackend) Cursor() (int, int) { return darwin.Location() }

func (*macBackend) Permissions() (string, string) {
	screen, input := protocol.RemoteDesktopPermDenied, protocol.RemoteDesktopPermDenied
	if loadCG() && cg.preflight() {
		screen = protocol.RemoteDesktopPermGranted
	}
	if darwin.CheckAccess(false) {
		input = protocol.RemoteDesktopPermGranted
	}
	return screen, input
}

// RequestGrant asks as macOS does, which adds this program to the list in System Settings, and opens that list: macOS shows its own prompt for the screen only once, so after a refusal nothing else would happen.
func (b *macBackend) RequestGrant(grant string) error {
	screen, input := b.Permissions()
	pane := ""
	if grant != protocol.RemoteDesktopGrantScreen && input == protocol.RemoteDesktopPermDenied && !darwin.CheckAccess(true) {
		pane = "Privacy_Accessibility"
	}
	if grant != protocol.RemoteDesktopGrantInput && screen == protocol.RemoteDesktopPermDenied && loadCG() && !cg.request() {
		pane = "Privacy_ScreenCapture"
	}
	if pane == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), openSettingsTimeout)
	defer cancel()
	if err := exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?"+pane).Run(); err != nil {
		return fmt.Errorf("open System Settings on this computer: %w", err)
	}
	return nil
}

// CoreGraphics event types and buttons for a drag, which robotgo's Move does not post: it moves with no button, and apps then see no drag.
const (
	cgEventLeftMouseDragged  = 6
	cgEventRightMouseDragged = 7
	cgEventOtherMouseDragged = 27
	cgHIDEventTap            = 0
)

func (*macBackend) MoveTo(x, y int, held string) error {
	if held == "" || !loadCG() {
		return darwin.Move(x, y)
	}
	typ, button := uint32(cgEventLeftMouseDragged), uint32(0)
	switch held {
	case protocol.RemoteButtonRight:
		typ, button = cgEventRightMouseDragged, 1
	case protocol.RemoteButtonMiddle:
		typ, button = cgEventOtherMouseDragged, 2
	}
	ev := cg.createMouse(0, typ, cgPoint{X: float64(x), Y: float64(y)}, button)
	if ev == 0 {
		return darwin.Move(x, y)
	}
	cg.post(cgHIDEventTap, ev)
	cg.release(ev)
	return nil
}

func (*macBackend) Button(button string, down bool) error {
	if down {
		return darwin.MouseDown(robotgoButton(button))
	}
	return darwin.MouseUp(robotgoButton(button))
}

func (*macBackend) Click(button string, clicks int) error {
	return darwin.Click(robotgoButton(button), clicks > 1)
}

func (*macBackend) Scroll(dx, dy int) error {
	// robotgo counts positive y up and positive x left.
	return darwin.Scroll(-dx, -dy)
}

func (*macBackend) Key(key string, modifiers []string, down, up bool) error {
	mods := robotgoModifiers(modifiers)
	switch {
	case down:
		return darwin.KeyToggle(robotgoKey(key), append([]any{"down"}, mods...)...)
	case up:
		return darwin.KeyToggle(robotgoKey(key), append([]any{"up"}, mods...)...)
	}
	return darwin.KeyTap(robotgoKey(key), mods...)
}

func (*macBackend) Type(text string) error { return darwin.TypeStr(text) }

// robotgoButton maps a protocol button to robotgo's name.
func robotgoButton(b string) string {
	switch b {
	case protocol.RemoteButtonRight:
		return "right"
	case protocol.RemoteButtonMiddle:
		return "center"
	}
	return "left"
}
