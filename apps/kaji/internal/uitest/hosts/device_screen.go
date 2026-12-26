//go:build !js

package hosts

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakePhone is an attached phone that shows a home screen and records its input.
type fakePhone struct {
	mu    sync.Mutex
	input []string
}

func (*fakePhone) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: protocol.FirstDeviceDisplayID, Width: 540, Height: 1170, Scale: 1, Name: "Pixel 9"}}
}

func (p *fakePhone) Screen(int) remotedesktop.DeviceScreen { return p }

func (*fakePhone) Capture() (*image.RGBA, error) {
	img := image.NewRGBA(image.Rect(0, 0, 540, 1170))
	fill := func(r image.Rectangle, c color.RGBA) { draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src) }
	fill(img.Bounds(), color.RGBA{0x1f, 0x3b, 0x4d, 0xff})
	fill(image.Rect(40, 90, 500, 160), color.RGBA{0xf2, 0xf4, 0xf6, 0xff})
	tints := []color.RGBA{{0x4c, 0x9f, 0x70, 0xff}, {0xe0, 0x8e, 0x45, 0xff}, {0x5b, 0x7d, 0xc4, 0xff}, {0xc4, 0x5b, 0x6e, 0xff}}
	for i := range 16 {
		x, y := 40+(i%4)*120, 640+(i/4)*120
		fill(image.Rect(x, y, x+84, y+84), tints[(i+i/4)%len(tints)])
	}
	return img, nil
}

func (p *fakePhone) Input(in protocol.RemoteDesktopInput) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.input = append(p.input, fmt.Sprintf("%s %.1f,%.1f %s", in.Kind, in.X, in.Y, in.Key))
	return nil
}

func (p *fakePhone) got(want string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Contains(p.input, want)
}

// RemoteDesktopShowsDevice shows a phone attached to the host from the same menu as the host's displays, and operates it.
func RemoteDesktopShowsDevice(t *testing.T) {
	screen, phone := &fakeHostScreen{}, &fakePhone{}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen, RemoteDesktopDevices: phone})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	// The app's state belongs to its own goroutine on a target, so a condition asks there and gets the answer on a later look.
	frame := func(cond func(core.Size) bool) func() bool {
		var ok atomic.Bool
		return func() bool {
			ui.Post(func() { ok.Store(cond(app.RemoteDesktop.FrameSize.GetUntracked())) })
			return ok.Load()
		}
	}
	var supported atomic.Bool
	ui.WaitUntil(5*time.Second, func() bool {
		ui.Post(func() { supported.Store(app.RemoteDesktop.Supported()) })
		return supported.Load()
	})
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
	ui.WaitFor("id:remote-desktop-display", 5*time.Second)
	ui.Press("id:remote-desktop-display")
	ui.WaitFor("id:remote-desktop-display-1", 5*time.Second)
	ui.Settle()
	ui.Screenshot("device-screens/menu")
	ui.Press("id:remote-desktop-display-1")
	ui.WaitUntil(10*time.Second, frame(func(s core.Size) bool { return s.Height > s.Width && s.Width > 0 }))
	ui.WaitFor("id:remote-desktop-frame", 5*time.Second)
	ui.Settle()
	ui.Screenshot("device-screens/phone")

	middle := centerOf(ui, "id:remote-desktop-screen")
	ui.MouseDownAt("id:remote-desktop-screen", middle, core.MouseButtonLeft)
	ui.MouseUpAt("id:remote-desktop-screen", middle, core.MouseButtonLeft)
	ui.Key("escape")
	ui.WaitUntil(5*time.Second, func() bool {
		return phone.got("down 0.5,0.5 ") && phone.got("up 0.5,0.5 ") && phone.got("key 0.0,0.0 escape")
	})
	if in := screen.all(); len(in) != 0 {
		t.Fatalf("the host got the phone's input: %q", in)
	}

	// Opened again, the view starts with the host's own screen.
	ui.Press("id:remote-desktop-close")
	ui.WaitForGone("id:remote-desktop", 5*time.Second)
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitUntil(10*time.Second, frame(func(s core.Size) bool { return s.Width > s.Height }))
}
