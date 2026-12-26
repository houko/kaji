//go:build !js

package hosts

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeHostScreen is an 800x500-point display that draws a few windows and records the input it is given.
type fakeHostScreen struct {
	mu    sync.Mutex
	input []string
	// noScreen and noInput are grants the host has not given; checks counts how often they were read.
	noScreen, noInput bool
	checks            int
	// fitted is where the light window is while it has the shape of a client's screen; noWindow leaves none in front.
	fitted   image.Rectangle
	noWindow bool
	drains   int
}

// FitWindow gives the light window a shape of w by h, 440 points tall at most.
func (f *fakeHostScreen) FitWindow(_ protocol.RemoteDisplay, w, h int) (remotedesktop.FittedWindow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noWindow {
		return nil, errors.New("no window is in front on this computer")
	}
	scale := min(1, 440/float64(h))
	f.fitted = image.Rect(60, 40, 60+int(float64(w)*scale), 40+int(float64(h)*scale))
	return f, nil
}

func (f *fakeHostScreen) Bounds() (image.Rectangle, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fitted, !f.fitted.Empty()
}

func (f *fakeHostScreen) Restore() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fitted = image.Rectangle{}
}

func (*fakeHostScreen) Supported() (bool, string) { return true, "" }

func (*fakeHostScreen) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: 0, Width: 800, Height: 500, Scale: 1, Primary: true}}
}

func (f *fakeHostScreen) Capture(protocol.RemoteDisplay) (*image.RGBA, error) {
	fitted, _ := f.Bounds()
	img := image.NewRGBA(image.Rect(0, 0, 800, 500))
	fill := func(r image.Rectangle, c color.RGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				img.SetRGBA(x, y, c)
			}
		}
	}
	fill(img.Bounds(), color.RGBA{0x2b, 0x4c, 0x7e, 0xff})
	fill(image.Rect(0, 0, 800, 22), color.RGBA{0xe8, 0xe8, 0xea, 0xff})
	light := image.Rect(60, 70, 470, 360)
	if !fitted.Empty() {
		light = fitted
	}
	fill(light, color.RGBA{0xfa, 0xfa, 0xfa, 0xff})
	fill(image.Rect(light.Min.X, light.Min.Y, light.Max.X, light.Min.Y+26), color.RGBA{0xd6, 0xd6, 0xda, 0xff})
	for y := light.Min.Y + 44; y+8 < light.Max.Y; y += 22 {
		fill(image.Rect(light.Min.X+18, y, light.Max.X-18-(y*37)%90, y+8), color.RGBA{0xb4, 0xb8, 0xc2, 0xff})
	}
	if fitted.Empty() {
		fill(image.Rect(380, 180, 740, 440), color.RGBA{0x1e, 0x1e, 0x22, 0xff})
		fill(image.Rect(380, 180, 740, 204), color.RGBA{0x3a, 0x3a, 0x40, 0xff})
	}
	return img, nil
}

func (*fakeHostScreen) Cursor() (int, int) { return 400, 250 }

func (f *fakeHostScreen) Permissions() (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	perm := func(missing bool) string {
		if missing {
			return protocol.RemoteDesktopPermDenied
		}
		return protocol.RemoteDesktopPermGranted
	}
	return perm(f.noScreen), perm(f.noInput)
}

func (f *fakeHostScreen) RequestGrant(grant string) error { return f.record("grant %s", grant) }

func (f *fakeHostScreen) setGrants(screen, input bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noScreen, f.noInput = !screen, !input
}

func (f *fakeHostScreen) checked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks
}

func (f *fakeHostScreen) record(format string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.input = append(f.input, fmt.Sprintf(format, args...))
	return nil
}

func (f *fakeHostScreen) MoveTo(x, y int, held string) error {
	return f.record("move %d,%d %s", x, y, held)
}

func (f *fakeHostScreen) Button(b string, down bool) error { return f.record("button %s %v", b, down) }

func (f *fakeHostScreen) Click(b string, n int) error { return f.record("click %s %d", b, n) }

func (f *fakeHostScreen) Scroll(dx, dy int) error { return f.record("scroll %d,%d", dx, dy) }

func (f *fakeHostScreen) Key(k string, mods []string, _, _ bool) error {
	return f.record("key %s %s", k, strings.Join(mods, "+"))
}

func (f *fakeHostScreen) Type(t string) error { return f.record("type %s", t) }

// waitInput waits for an input matching want (a prefix) and returns it.
func (f *fakeHostScreen) waitInput(t *testing.T, ui *nsgotest.App, want string) string {
	t.Helper()
	var got string
	ui.WaitUntil(5*time.Second, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, in := range f.input {
			if strings.HasPrefix(in, want) {
				got = in
				return true
			}
		}
		return false
	})
	return got
}

func (f *fakeHostScreen) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.input...)
}

// drain waits until every input sent so far is in: they come in order, so once one more is there, none is on its way.
func (f *fakeHostScreen) drain(t *testing.T, ui *nsgotest.App, app *state.AppState) {
	t.Helper()
	f.mu.Lock()
	f.drains++
	last := fmt.Sprintf("drained %d", f.drains)
	f.mu.Unlock()
	ui.Post(func() {
		app.RemoteDesktop.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: last})
	})
	f.waitInput(t, ui, "type "+last)
}

// clear forgets the inputs so far, also those still on their way.
func (f *fakeHostScreen) clear(t *testing.T, ui *nsgotest.App, app *state.AppState) {
	t.Helper()
	f.drain(t, ui, app)
	f.reset()
}

func (f *fakeHostScreen) reset() {
	f.mu.Lock()
	f.input = nil
	f.mu.Unlock()
}

func startRemoteDesktopApp(t *testing.T, env core.Environment, w, h core.Points) (*nsgotest.App, *server.Daemon, *state.AppState, *fakeHostScreen) {
	t.Helper()
	screen := &fakeHostScreen{}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(w, h), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	return ui, d, app, screen
}

// within reports whether an input "move x,y" lands within 3 points of x, y.
func movedNear(in string, x, y int) bool {
	var gx, gy int
	if _, err := fmt.Sscanf(in, "move %d,%d", &gx, &gy); err != nil {
		return false
	}
	return abs(gx-x) <= 3 && abs(gy-y) <= 3
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func RemoteDesktopFromDesktop(t *testing.T) {
	ui, d, app, screen := startRemoteDesktopApp(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}, 1280, 820)
	ui.WaitFor("id:home-surface", 5*time.Second)
	ui.WaitUntil(5*time.Second, app.RemoteDesktop.Supported)

	// The sidebar's More menu opens it. Off on the host: the view says so and turns it on in place, which connects at once.
	ui.Press("id:nav-more")
	ui.WaitFor("id:nav-more-remote-desktop", 3*time.Second)
	ui.Press("id:nav-more-remote-desktop")
	ui.WaitFor("text:Remote control is off on this computer", 5*time.Second)
	shotBothThemes(t, ui, app, ui, "remote-desktop-off")
	ui.Press("id:remote-desktop-enable")
	ui.WaitUntil(5*time.Second, func() bool { return d.Config().RemoteDesktop })
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
	ui.WaitFor("text:Controlling", 5*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-live-desktop")

	// The picture fills the area centered, so its middle is the display's middle.
	ui.HoverAt("id:remote-desktop-screen", centerOf(ui, "id:remote-desktop-screen"))
	if in := screen.waitInput(t, ui, "move "); !movedNear(in, 400, 250) {
		t.Fatalf("hovering the middle moved to %q", in)
	}
	screen.reset()
	ui.MouseDownAt("id:remote-desktop-screen", centerOf(ui, "id:remote-desktop-screen"), core.MouseButtonRight)
	ui.MouseUpAt("id:remote-desktop-screen", centerOf(ui, "id:remote-desktop-screen"), core.MouseButtonRight)
	screen.waitInput(t, ui, "button right true")
	screen.waitInput(t, ui, "button right false")
	ui.Wheel("id:remote-desktop-screen", core.Point{Y: 80}, core.Modifiers{})
	if in := screen.waitInput(t, ui, "scroll "); in != "scroll 0,2" {
		t.Fatalf("two lines of wheel scrolled %q", in)
	}
	ui.Key("mod+c")
	if in := screen.waitInput(t, ui, "key c"); in != "key c cmd" {
		t.Fatalf("Command-C reached the host as %q", in)
	}

	ui.Press("id:remote-desktop-close")
	ui.WaitForGone("id:remote-desktop", 5*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ui.WaitUntil(5*time.Second, func() bool {
		st, err := cl.RemoteDesktopStatus(ctx)
		return err == nil && len(st.Sessions) == 0
	})
}

// RemoteDesktopFallsBackToFrames checks that a host whose video session does not start still shows its screen.
func RemoteDesktopFallsBackToFrames(t *testing.T) {
	var tries atomic.Int32
	screen := &fakeHostScreen{}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen,
		RemoteDesktopVideo: func(context.Context, io.ReadWriteCloser) error { tries.Add(1); return errors.New("no encoder here") }})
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
	ui.WaitUntil(5*time.Second, app.RemoteDesktop.Supported)
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-frame", 20*time.Second)
	if tries.Load() != 1 {
		t.Fatalf("%d video sessions tried, want 1", tries.Load())
	}
	ui.HoverAt("id:remote-desktop-screen", centerOf(ui, "id:remote-desktop-screen"))
	screen.waitInput(t, ui, "move ")
}

func RemoteDesktopSettingsSwitch(t *testing.T) {
	ui, d, app, _ := startRemoteDesktopApp(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}, 1280, 820)
	ui.WaitFor("id:home-surface", 5*time.Second)
	ui.WaitUntil(5*time.Second, app.RemoteDesktop.Supported)

	// Settings > General: the switch, and while it is on the grants the host has given.
	ui.Post(func() { app.OpenSetting("general.browser-tools") })
	ui.WaitFor("id:settings-remote-desktop-switch", 5*time.Second)
	ui.Press("id:settings-remote-desktop-switch")
	ui.WaitUntil(5*time.Second, func() bool { return d.Config().RemoteDesktop })
	ui.WaitFor("text:Accessibility: mouse and keyboard", 5*time.Second)
	ui.Advance(2 * time.Second)
	ui.Settle()
	ui.Screenshot("remote-desktop-settings")
	ui.Press("id:settings-remote-desktop-switch")
	ui.WaitUntil(5*time.Second, func() bool { return !d.Config().RemoteDesktop })
	ui.WaitForGone("text:Accessibility: mouse and keyboard", 5*time.Second)
}

// RemoteDesktopGrants asks for each grant on its own and shows it as allowed once the host's user gave it, without another press.
func RemoteDesktopGrants(t *testing.T) {
	ui, d, app, screen := startRemoteDesktopApp(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}, 1280, 820)
	screen.setGrants(false, false)
	ui.WaitFor("id:home-surface", 5*time.Second)
	ui.WaitUntil(5*time.Second, app.RemoteDesktop.Supported)
	ui.Post(func() { app.OpenSetting("general.remote-desktop") })
	ui.WaitFor("id:settings-remote-desktop-switch", 5*time.Second)
	ui.Press("id:settings-remote-desktop-switch")
	ui.WaitUntil(5*time.Second, func() bool { return d.Config().RemoteDesktop })
	const askScreen, askInput = "id:settings-remote-desktop-request-screen", "id:settings-remote-desktop-request-input"
	ui.WaitFor(askScreen, 5*time.Second)
	ui.WaitFor(askInput, 5*time.Second)
	if ui.Exists("text:The request shows on") {
		t.Fatal("this computer needs no hint where its own request shows")
	}
	ui.Advance(2 * time.Second)
	ui.Settle()
	ui.Screenshot("remote-desktop-grants/01-missing")

	ui.Press(askScreen)
	screen.waitInput(t, ui, "grant screen")
	screen.setGrants(true, false)
	ui.Advance(2 * time.Second)
	ui.WaitForGone(askScreen, 5*time.Second)
	if !ui.Exists(askInput) {
		t.Fatal("the other grant is still missing")
	}
	ui.Settle()
	ui.Screenshot("remote-desktop-grants/02-screen-allowed")

	// The grant that was asked for is there, so nothing keeps asking the host.
	ui.Advance(2 * time.Second)
	ui.Settle()
	before := screen.checked()
	ui.Advance(10 * time.Second)
	ui.Settle()
	if n := screen.checked(); n != before {
		t.Fatalf("the host was asked %d more times after the grant", n-before)
	}

	// Leaving the page ends the checks for a grant nobody gave.
	ui.Press(askInput)
	screen.waitInput(t, ui, "grant input")
	ui.Post(func() { app.OpenSetting("appearance.theme") })
	ui.WaitForGone(askInput, 5*time.Second)
	ui.Settle()
	before = screen.checked()
	ui.Advance(10 * time.Second)
	ui.Settle()
	if n := screen.checked(); n != before {
		t.Fatalf("the host was asked %d more times after the page closed", n-before)
	}

	// Seen from another device, the row says where to look.
	ui.Post(func() {
		hosts := slices.Clone(app.Hosts.GetUntracked())
		for i := range hosts {
			hosts[i].IsLocal = false
		}
		app.Hosts.Set(hosts)
		app.OpenSetting("general.remote-desktop")
	})
	ui.WaitFor(askInput, 5*time.Second)
	ui.WaitFor("text:The request shows on", 5*time.Second)
	ui.Advance(2 * time.Second)
	ui.Settle()
	ui.Screenshot("remote-desktop-grants/03-other-device")
}

// RemoteDesktopHostNoticeEndsControl checks both ways the host shows it is controlled: a dot over the screen where panels dock at its edge, else a banner in the window.
func RemoteDesktopHostNoticeEndsControl(t *testing.T) {
	t.Run("banner", func(t *testing.T) {
		testRemoteDesktopHostNotice(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})
	})
	t.Run("dot", func(t *testing.T) {
		testRemoteDesktopHostNotice(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, CanDockPanels: true})
	})
}

func testRemoteDesktopHostNotice(t *testing.T, env core.Environment) {
	ui, d, app, _ := startRemoteDesktopApp(t, env, 1280, 820)
	// The platform docks panels under nsgo test -target whatever env says, so each case names its screenshots apart.
	shot := ""
	if !env.CanDockPanels {
		shot = "-platform"
	}
	ui.WaitFor("id:home-surface", 5*time.Second)
	ui.WaitUntil(5*time.Second, app.RemoteDesktop.Supported)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	phone := client.New(client.Options{URL: d.WSURL(), ClientName: "Test iPhone"}, client.EventHandlers{})
	if err := phone.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = phone.Close() })
	cfg, err := phone.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := phone.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	stream, err := phone.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for f := range stream.Frames() {
			_ = stream.Ack(ctx, f.Header.Seq)
		}
	}()

	fixture.WaitState(t, ui, 5*time.Second, func() bool { return len(app.RemoteDesktop.ControlledBy()) > 0 })
	dot := remoteControlDotSurface(ui)
	if env.CanDockPanels && dot == nil {
		t.Fatal("no dot floats over the screen where panels dock")
	}
	if dot != nil {
		// A dot floats at the top of the screen, out of the picture the phone sees, and the window keeps no banner.
		cfg := remoteControlDotConfig(ui)
		if cfg.Dock.Edge != core.PlaceTop || !cfg.ExcludeFromCapture || !cfg.NoActivate || !cfg.Transparent {
			t.Fatalf("the dot's panel opened as %+v", cfg)
		}
		if ui.Exists("id:remote-control-notice") {
			t.Fatal("the window shows the banner as well as the dot")
		}
		shotBothThemes(t, ui, app, dot, "remote-desktop-host-dot"+shot)
		dot.Press("id:remote-control-dot-capsule")
		dot.WaitFor("text:Test iPhone is in control", 5*time.Second)
		shotBothThemes(t, ui, app, dot, "remote-desktop-host-dot-open"+shot)
		dot.Press("id:remote-control-dot-disconnect")
	} else {
		ui.WaitFor("id:remote-control-notice", 5*time.Second)
		ui.WaitFor("text:This computer is being controlled remotely by Test iPhone", 5*time.Second)
		ui.Settle()
		ui.Screenshot("remote-desktop-host-notice")
		ui.Press("id:remote-control-disconnect")
		ui.WaitForGone("id:remote-control-notice", 5*time.Second)
	}
	fixture.WaitState(t, ui, 5*time.Second, func() bool { return len(app.RemoteDesktop.ControlledBy()) == 0 })
	ui.WaitUntil(5*time.Second, func() bool { return strings.Contains(stream.Reason(), "ended on this computer") })
}

func RemoteDesktopFromPhone(t *testing.T) {
	ui, d, app, screen := startRemoteDesktopApp(t, core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 390, 844)
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-live-phone")

	if len(ui.QueryMounted("id:remote-desktop-drag")) == 0 {
		t.Skip("the touch gestures need a touch screen")
	}

	// A tap clicks where it lands; a long press right-clicks.
	mid := centerOf(ui, "id:remote-desktop-screen")
	ui.PressAt("id:remote-desktop-screen", mid)
	if in := screen.waitInput(t, ui, "move "); !movedNear(in, 400, 250) {
		t.Fatalf("a tap in the middle moved to %q", in)
	}
	screen.waitInput(t, ui, "click left 1")
	ui.LongPressAt("id:remote-desktop-screen", mid)
	screen.waitInput(t, ui, "click right 1")

	// A finger moving up scrolls the content down, as on the phone itself.
	screen.reset()
	ui.Drag("id:remote-desktop-screen", core.Point{Y: -20}, core.Point{Y: -60})
	if in := screen.waitInput(t, ui, "scroll "); !strings.HasPrefix(in, "scroll 0,") || strings.HasPrefix(in, "scroll 0,-") {
		t.Fatalf("an upward pan scrolled %q", in)
	}

	// Two fingers coming apart zoom the picture and scroll nothing. One finger then moves the picture, and two side by side scroll what is under them.
	const area = "id:remote-desktop-screen"
	// slide puts two fingers down around at and moves each by its way, in steps as short as a screen reports.
	slide := func(at core.Point, gap core.Points, a, b core.Point) {
		t.Helper()
		pa, pb := core.Point{X: at.X - gap/2, Y: at.Y}, core.Point{X: at.X + gap/2, Y: at.Y}
		first, second := ui.Touch(area, pa), ui.Touch(area, pb)
		for i := core.Points(1); i <= 40; i++ {
			first.Move(core.Point{X: pa.X + a.X*i/40, Y: pa.Y + a.Y*i/40})
			second.Move(core.Point{X: pb.X + b.X*i/40, Y: pb.Y + b.Y*i/40})
		}
		first.Lift()
		second.Lift()
	}
	wide := func() core.Points { return ui.Find("id:remote-desktop-frame").Frame.Size.Width }
	left := func() core.Points { return ui.Find("id:remote-desktop-frame").Frame.Origin.X }
	fits := wide()
	screen.clear(t, ui, app)
	slide(mid, 80, core.Point{X: -80, Y: -30}, core.Point{X: 80, Y: -30})
	zoomed := wide()
	if zoomed < fits*2 {
		t.Fatalf("two fingers coming apart made the picture %v wide, from %v", zoomed, fits)
	}
	was := left()
	ui.Drag(area, core.Point{X: 20}, core.Point{X: 60})
	if left() <= was || wide() != zoomed {
		t.Fatalf("one finger moved the zoomed picture from %v to %v, %v wide", was, left(), wide())
	}
	if in := screen.all(); len(in) > 0 {
		t.Fatalf("zooming and moving the picture reached the host as %q", in)
	}
	was = left()
	slide(mid, 80, core.Point{Y: -200}, core.Point{Y: -200})
	if in := screen.waitInput(t, ui, "scroll "); !strings.HasPrefix(in, "scroll 0,") || strings.HasPrefix(in, "scroll 0,-") {
		t.Fatalf("two fingers moving up scrolled %q", in)
	}
	if left() != was || wide() != zoomed {
		t.Fatalf("scrolling moved the picture from %v to %v, %v wide", was, left(), wide())
	}
	slide(mid, 260, core.Point{X: 110}, core.Point{X: -110})
	if wide() != fits {
		t.Fatalf("two fingers coming together left the picture %v wide, want %v", wide(), fits)
	}

	// In drag mode a pan holds the left button down.
	ui.Press("id:remote-desktop-drag")
	screen.reset()
	ui.Drag("id:remote-desktop-screen", core.Point{X: 30}, core.Point{X: 60})
	screen.waitInput(t, ui, "button left true")
	screen.waitInput(t, ui, "button left false")
	if all := screen.all(); !strings.Contains(strings.Join(all, "|"), " left|") {
		t.Fatalf("no move during the drag held the button: %q", all)
	}

	// As a trackpad the screen moves the pointer from where it is, and a tap clicks there, wherever the finger is.
	ui.Press("id:remote-desktop-trackpad")
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-phone-trackpad")
	lastMove := func() (x, y int) {
		for _, in := range screen.all() {
			if strings.HasPrefix(in, "move ") {
				_, _ = fmt.Sscanf(in, "move %d,%d", &x, &y)
			}
		}
		return x, y
	}
	screen.clear(t, ui, app)
	f := ui.Touch(area, mid)
	f.Move(core.Point{X: mid.X + 60, Y: mid.Y + 20})
	f.Lift()
	screen.waitInput(t, ui, "move ")
	screen.drain(t, ui, app)
	x, y := lastMove()
	screen.reset()
	ui.Touch(area, core.Point{X: mid.X - 90, Y: mid.Y - 40}).Lift()
	screen.waitInput(t, ui, "click left 1")
	if cx, cy := lastMove(); cx != x || cy != y {
		t.Fatalf("a tap clicked at %d,%d, away from the pointer at %d,%d", cx, cy, x, y)
	}
	if app.RemoteDesktop.Touch.GetUntracked() != state.RemoteTouchPad {
		t.Fatal("the trackpad is not chosen")
	}

	// Full screen leaves the picture alone with a button to come back, on the same stream.
	height := ui.Find(area).Frame.Size.Height
	ui.Press("id:remote-desktop-full")
	ui.WaitForGone("id:remote-desktop-keyboard", 3*time.Second)
	ui.Settle()
	if full := ui.Find(area).Frame.Size.Height; full <= height+60 || full < 840 {
		t.Fatalf("the picture has %v of the screen's height in full screen, and %v before", full, height)
	}
	shotBothThemes(t, ui, app, ui, "remote-desktop-phone-full")
	ui.Press("id:remote-desktop-full-leave")
	ui.WaitFor("id:remote-desktop-keyboard", 3*time.Second)

	// The key bar types text and sends shortcuts with a held modifier.
	ui.Press("id:remote-desktop-keyboard")
	ui.WaitFor("id:remote-desktop-keybar", 3*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-phone-keyboard")
	ui.Type("id:remote-desktop-type", "hello")
	ui.Submit("id:remote-desktop-type")
	screen.waitInput(t, ui, "type hello")
	ui.Press("id:remote-desktop-mod-cmd")
	ui.Type("id:remote-desktop-type", "v")
	ui.Submit("id:remote-desktop-type")
	if in := screen.waitInput(t, ui, "key v"); in != "key v cmd" {
		t.Fatalf("Command-V from the key bar reached the host as %q", in)
	}
	ui.Press("id:remote-desktop-key-esc")
	screen.waitInput(t, ui, "key escape")

	// A modifier tapped twice stays for more than one key, until it is tapped again.
	ui.Press("id:remote-desktop-mod-shift")
	ui.Press("id:remote-desktop-mod-shift")
	ui.WaitFor("id:remote-desktop-mod-shift-locked", 3*time.Second)
	for _, want := range []string{"key down shift", "key down shift", "key down "} {
		if want == "key down " {
			ui.Press("id:remote-desktop-mod-shift")
		}
		screen.reset()
		ui.Press("id:remote-desktop-key-down")
		if in := screen.waitInput(t, ui, "key down"); in != want {
			t.Fatalf("the arrow key reached the host as %q, want %q", in, want)
		}
	}

	// The usual shortcuts are a tap each, and fn brings the keys behind them.
	mod := protocol.RemoteModCtrl
	if app.Client().ServerInfo().OS == "darwin" {
		mod = protocol.RemoteModMeta
	}
	screen.reset()
	ui.Press("id:remote-desktop-shortcut-copy")
	if in, want := screen.waitInput(t, ui, "key c"), "key c "+mod; in != want {
		t.Fatalf("Copy reached the host as %q, want %q", in, want)
	}
	ui.Press("id:remote-desktop-fn")
	ui.WaitFor("id:remote-desktop-key-f5", 3*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-phone-fn")
	ui.Press("id:remote-desktop-key-f5")
	screen.waitInput(t, ui, "key f5")
	ui.Press("id:remote-desktop-key-pagedown")
	screen.waitInput(t, ui, "key pagedown")
}

// RemoteDesktopFitsAWindow shows the host's window in front in the phone's shape and gives it back.
func RemoteDesktopFitsAWindow(t *testing.T) {
	ui, d, app, screen := startRemoteDesktopApp(t, core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 390, 844)
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	rd := app.RemoteDesktop
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
	ui.Settle()
	ui.Screenshot("remote-desktop-fit/before")
	ui.WaitUntil(5*time.Second, func() bool { return rd.FrameSize.GetUntracked() == core.Size{Width: 800, Height: 500} })
	if len(ui.QueryMounted("id:remote-desktop-fit")) == 0 {
		t.Skip("the dock needs a touch screen")
	}

	// The window fills the phone, and a tap in its middle lands in the middle of the window.
	ui.Press("id:remote-desktop-fit")
	var room core.Size
	ui.WaitUntil(10*time.Second, func() bool {
		s := rd.FrameSize.GetUntracked()
		room = rd.ViewSize.GetUntracked()
		return s.Height == 440 && s.Width < 300
	})
	ui.WaitFor("id:remote-desktop-frame", 5*time.Second)
	ui.Settle()
	ui.Screenshot("remote-desktop-fit/after")
	at, _ := screen.Bounds()
	if got, want := float64(at.Dx())/float64(at.Dy()), float64(room.Width/room.Height); got < want*0.98 || got > want*1.02 {
		t.Fatalf("the window has the shape %v, the phone %v", at, room)
	}
	screen.reset()
	ui.PressAt("id:remote-desktop-screen", centerOf(ui, "id:remote-desktop-screen"))
	if in := screen.waitInput(t, ui, "move "); !movedNear(in, (at.Min.X+at.Max.X)/2, (at.Min.Y+at.Max.Y)/2) {
		t.Fatalf("a tap in the middle of the window at %v moved to %q", at, in)
	}

	// Pressed again, the whole display is back and so is the window's place.
	ui.Press("id:remote-desktop-fit")
	ui.WaitUntil(10*time.Second, func() bool { _, fitted := screen.Bounds(); return rd.FrameSize.GetUntracked().Width == 800 && !fitted })

	// Without a window in front a notice says so, and the whole display stays.
	screen.mu.Lock()
	screen.noWindow = true
	screen.mu.Unlock()
	ui.Press("id:remote-desktop-fit")
	ui.WaitFor("text:/no window is in front/", 10*time.Second)
	ui.WaitUntil(10*time.Second, func() bool {
		return rd.FrameSize.GetUntracked().Width == 800 && rd.Phase.GetUntracked() == state.RemoteDesktopLive && !rd.Fit.GetUntracked()
	})
}

// centerOf is the middle of the view selector names, in its own coordinates.
func centerOf(ui *nsgotest.App, selector string) core.Point {
	b := ui.Find(selector).Frame
	return core.Point{X: b.Size.Width / 2, Y: b.Size.Height / 2}
}

// remoteControlDotSurface is the panel of the dot that floats over the screen while the computer is controlled, nil where the platform shows the banner in the window instead.
func remoteControlDotSurface(ui *nsgotest.App) *nsgotest.Surface {
	for _, s := range ui.Surfaces() {
		if s.Exists("id:remote-control-dot") {
			return s
		}
	}
	return nil
}

func remoteControlDotConfig(ui *nsgotest.App) nsgotest.SurfaceConfig {
	for _, c := range ui.Opened {
		if c.Kind == nsgotest.SurfacePanel {
			return c
		}
	}
	return nsgotest.SurfaceConfig{}
}

// shotBothThemes screenshots target as name in the light theme and as name-dark in the dark one, then puts the app's theme back. Under -target it also checks the dark picture is the darker of the two, so the view follows the app's theme rather than keeping one palette for both; headless has no pixels to compare, and a panel kept out of captures shows none either.
func shotBothThemes(t *testing.T, ui *nsgotest.App, app *state.AppState, target interface {
	Capture() image.Image
	Screenshot(string)
}, name string) {
	t.Helper()
	was := fixture.ReadState(ui, app.AppearancePref.GetUntracked)
	shoot := func(theme, shot string) float64 {
		ui.Post(func() { _ = app.AppearancePref.Set(theme) })
		ui.Settle()
		// A GPU view draws the theme's change in its next frame, which the clock brings.
		ui.Advance(100 * time.Millisecond)
		target.Screenshot(shot)
		if fixture.Headless() {
			return 0
		}
		return meanLuma(target.Capture())
	}
	light := shoot("light", name)
	dark := shoot("dark", name+"-dark")
	ui.Post(func() { _ = app.AppearancePref.Set(was) })
	ui.Settle()
	if light > 0 && dark >= light {
		t.Fatalf("%s: the dark theme (mean luma %.0f) is no darker than the light one (%.0f)", name, dark, light)
	}
}

// meanLuma is the mean luma, 0 to 255, of img's opaque pixels; a transparent panel's empty corners do not count.
func meanLuma(img image.Image) float64 {
	var sum, n float64
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a < 0xf000 {
				continue
			}
			sum += (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 257
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / n
}
