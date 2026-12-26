//go:build !js

package hosts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-media/codec"
	remote "github.com/nsgo-dev/nsgo-remote/server"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// videoHost serves a fakeHostScreen as an nsgo-remote session with a real encoder, recording the input it is given there.
type videoHost struct{ screen *fakeHostScreen }

type videoHostFrame struct{ at time.Time }

func (videoHostFrame) Size() (int, int)  { return 800, 500 }
func (f videoHostFrame) Time() time.Time { return f.at }

func (videoHost) Next(ctx context.Context) (remote.Frame, error) {
	select {
	case <-time.After(30 * time.Millisecond):
		return videoHostFrame{time.Now()}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (videoHost) Codecs() []string { return []string{codec.H264} }

// needVideo skips a test on a machine that cannot encode a videoHost's pictures or decode them, as a virtual Mac cannot.
func needVideo(t *testing.T) {
	t.Helper()
	enc, err := codec.NewEncoder(codec.EncoderConfig{Codec: codec.H264, Width: 800, Height: 500, FPS: 30, BitRate: 4_000_000})
	if err != nil {
		t.Skipf("no H.264 encoder here: %v", err)
	}
	enc.Close()
	needDecoder(t)
}

func needDecoder(t *testing.T) {
	t.Helper()
	caps, err := codec.Decoders()
	if err != nil || !slices.ContainsFunc(caps, func(c codec.Capability) bool { return c.Codec == codec.H264 }) {
		t.Skipf("no H.264 decoder here: %v", err)
	}
}

// brokenEncoder is a videoHost whose encoder does not open, though it said it could.
type brokenEncoder struct{ videoHost }

func (brokenEncoder) New(string, int, int) (remote.Encoder, error) {
	return nil, errors.New("no free encoder session")
}

// RemoteDesktopEncoderFails shows single pictures once the encoder of a video session that is already connected does not open.
func RemoteDesktopEncoderFails(t *testing.T) {
	needDecoder(t)
	screen := &fakeHostScreen{}
	var tries atomic.Int32
	d := startVideoHost(t, screen, func(ctx context.Context, stream io.ReadWriteCloser, cfg remote.Config) error {
		tries.Add(1)
		cfg.Encoders = brokenEncoder{videoHost{screen}}
		err := remote.New(cfg).Serve(ctx, stream)
		if errors.Is(err, remote.ErrEncoder) {
			return errors.New(protocol.RemoteDesktopNoEncoder) // as the command that serves a session says it
		}
		return err
	})
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop} // which has a pointer to hover with
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-frame", 20*time.Second)
	if n := tries.Load(); n != 1 {
		t.Fatalf("%d video sessions tried, want 1", n)
	}
	ui.HoverAt("id:remote-desktop-screen", centerOf(ui, "id:remote-desktop-screen"))
	screen.waitInput(t, ui, "move ")
}

func (h videoHost) New(name string, w, ht int) (remote.Encoder, error) {
	enc, err := codec.NewEncoder(codec.EncoderConfig{Codec: name, Width: w, Height: ht, FPS: 30, BitRate: 4_000_000})
	if err != nil {
		return nil, err
	}
	img, err := h.screen.Capture(protocol.RemoteDisplay{})
	if err != nil {
		return nil, err
	}
	bgra := slices.Clone(img.Pix)
	for i := 0; i < len(bgra); i += 4 {
		bgra[i], bgra[i+2] = bgra[i+2], bgra[i]
	}
	return videoHostEncoder{enc, bgra}, nil
}

type videoHostEncoder struct {
	enc  *codec.Encoder
	bgra []byte
}

func (e videoHostEncoder) Encode(_ remote.Frame, key bool) ([]byte, bool, error) {
	au, err := e.enc.Encode(codec.Frame{Format: codec.BGRA, Width: 800, Height: 500, Data: e.bgra}, key)
	return au.Data, au.Keyframe, err
}

func (e videoHostEncoder) Close() error { return e.enc.Close() }

func (h videoHost) Key(usage uint16, down bool) { _ = h.screen.record("usage %#x %v", usage, down) }
func (h videoHost) Text(text string)            { _ = h.screen.record("type %s", text) }
func (h videoHost) Pointer(x, y int, b remote.Buttons) {
	_ = h.screen.record("move %d,%d held %d", x, y, b)
}
func (h videoHost) Wheel(dx, dy int) { _ = h.screen.record("wheel %d,%d", dx, dy) }

func (videoHost) Follow(int, int, float64) error { return nil }
func (videoHost) Restore() error                 { return nil }

// fakeCover stands in for the windows that keep a host's displays dark.
type fakeCover struct {
	up atomic.Bool
	// broken has it fail to go up.
	broken atomic.Bool
	ended  atomic.Pointer[func(error)]
}

func (c *fakeCover) Show(_ context.Context, ended func(error)) (func(), error) {
	if c.broken.Load() {
		return nil, errors.New("captures show it")
	}
	c.ended.Store(&ended)
	c.up.Store(true)
	return func() { c.up.Store(false) }, nil
}

// startVideoHost starts a daemon that allows remote desktop and hands each video session of screen to serve.
func startVideoHost(t *testing.T, screen *fakeHostScreen, serve func(ctx context.Context, stream io.ReadWriteCloser, cfg remote.Config) error) *server.Daemon {
	t.Helper()
	host := videoHost{screen}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen,
		RemoteDesktopVideo: func(ctx context.Context, stream io.ReadWriteCloser) error {
			err := serve(ctx, stream, remote.Config{Capturer: host, Encoders: host, Injector: host, Display: host})
			if ctx.Err() != nil {
				return nil // the daemon ended it and says why, as with a worker process
			}
			return err
		}})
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
	return d
}

// RemoteDesktopVideoFromPhone checks that a phone shows a host's video and that its fingers and key bar do there what they do on frames.
func RemoteDesktopVideoFromPhone(t *testing.T) {
	needVideo(t)
	screen := &fakeHostScreen{}
	var sessions atomic.Int32
	cover := &fakeCover{}
	d := startVideoHost(t, screen, func(ctx context.Context, stream io.ReadWriteCloser, cfg remote.Config) error {
		sessions.Add(1)
		cfg.PrivacyScreen = cover
		return remote.New(cfg).Serve(ctx, stream)
	})
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:session", 20*time.Second)
	if ui.Exists("id:remote-desktop-frame") {
		t.Fatal("the phone shows frames beside the video")
	}
	if len(ui.QueryMounted("id:remote-desktop-drag")) == 0 {
		t.Skip("the touch gestures need a touch screen")
	}

	// A tap lands only once a picture is drawn; it clicks what is under it.
	mid := centerOf(ui, "id:session")
	ui.WaitUntil(10*time.Second, func() bool {
		ui.Advance(16 * time.Millisecond)
		ui.Touch("id:session", mid).Lift()
		return slices.ContainsFunc(screen.all(), func(in string) bool { return strings.HasSuffix(in, "held 1") })
	})
	if in := screen.waitInput(t, ui, "move "); !movedNear(in, 400, 250) {
		t.Fatalf("a tap in the middle moved to %q", in)
	}
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-video-phone")
	around := map[string]core.Color{}
	for _, theme := range []string{"light", "dark"} {
		ui.Post(func() { _ = app.AppearancePref.Set(theme) })
		ui.Settle()
		around[theme] = ui.Find("id:remote-desktop-video").Style.Background
	}
	if around["light"] == around["dark"] || around["light"].IsDeferred() {
		t.Fatalf("what is around the picture stays %v in both themes", around)
	}
	if n := sessions.Load(); n != 1 {
		t.Fatalf("%d video sessions after a change of theme, want the same one", n)
	}

	// The session starts out as the user left the switch, off at first, and turning it on tells the host in the same session.
	ui.Press("id:remote-desktop-options")
	ui.WaitFor("id:remote-desktop-sharp", 3*time.Second)
	if app.RemoteDesktop.Sharp.GetUntracked() {
		t.Fatal("the picture stays sharp before anyone asked for it")
	}
	ui.Press("id:remote-desktop-sharp")
	ui.Settle()
	if !app.RemoteDesktop.Sharp.GetUntracked() {
		t.Fatal("the switch does nothing")
	}

	// Saving data is another wish for the same session: the pictures come at 20 a second at most.
	ui.Press("id:remote-desktop-saving")
	ui.WaitUntil(10*time.Second, func() bool {
		ui.Advance(100 * time.Millisecond)
		fps := app.RemoteDesktop.VideoStats.GetUntracked().FPS
		return fps > 0 && fps <= 21
	})
	ui.Press("id:remote-desktop-saving")

	// The host keeps its own displays dark while the user asks for it, until somebody there wants them back.
	privacy := func(want state.RemotePrivacy) {
		t.Helper()
		ui.WaitUntil(5*time.Second, func() bool { return app.RemoteDesktop.PrivateState.GetUntracked() == want })
		if up := cover.up.Load(); up != (want == state.RemoteCovered) {
			t.Fatalf("the host's displays are dark: %v, and the phone was told %v", up, want)
		}
		ui.Settle()
	}
	if cover.up.Load() || app.RemoteDesktop.Private.GetUntracked() {
		t.Fatal("the host's displays are dark before anyone asked for it")
	}
	ui.Press("id:remote-desktop-private")
	privacy(state.RemoteCovered)
	ui.Screenshot("remote-desktop-options-phone")
	ui.Press("id:remote-desktop-private")
	privacy(state.RemoteVisible)
	cover.broken.Store(true)
	ui.Press("id:remote-desktop-private")
	privacy(state.RemoteCannotCover)
	ui.WaitFor("id:remote-desktop-private-error", 3*time.Second)
	if !app.RemoteDesktop.Private.GetUntracked() {
		t.Fatal("a failed switch cannot be switched off")
	}
	ui.Screenshot("remote-desktop-private-failed-phone")
	ui.Press("id:remote-desktop-private")
	privacy(state.RemoteVisible)
	ui.WaitForGone("id:remote-desktop-private-error", 3*time.Second)
	cover.broken.Store(false)
	ui.Press("id:remote-desktop-private")
	privacy(state.RemoteCovered)
	cover.up.Store(false)
	(*cover.ended.Load())(nil)
	ui.WaitUntil(5*time.Second, func() bool { return !app.RemoteDesktop.Private.GetUntracked() })
	privacy(state.RemoteVisible)
	ui.WaitFor(locales.RemoteDesktopPrivateLifted(app.Scope), 3*time.Second)
	ui.Key("escape")
	ui.WaitForGone("id:remote-desktop-sharp", 3*time.Second)
	if n := sessions.Load(); n != 1 {
		t.Fatalf("%d video sessions after the switch, want the same one", n)
	}

	// Input arrives in order, so the taps are all in once the text after them is.
	ui.Post(func() {
		app.RemoteDesktop.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: "tapped"})
	})
	screen.waitInput(t, ui, "type tapped")

	// A finger moving up scrolls the content down; held still it right-clicks.
	screen.reset()
	f := ui.Touch("id:session", mid)
	f.Move(core.Point{X: mid.X, Y: mid.Y - 50})
	f.Lift()
	screen.waitInput(t, ui, "wheel 0,-120")
	if all := screen.all(); slices.ContainsFunc(all, func(in string) bool { return strings.HasSuffix(in, "held 1") }) {
		t.Fatalf("a scroll held the left button: %q", all)
	}
	screen.reset()
	f = ui.Touch("id:session", mid)
	ui.Advance(time.Second)
	waitHeld(t, ui, screen, remote.ButtonRight)
	f.Lift()

	// In drag mode a finger holds the left button down.
	ui.Press("id:remote-desktop-drag")
	screen.reset()
	f = ui.Touch("id:session", mid)
	f.Move(core.Point{X: mid.X + 40, Y: mid.Y})
	waitHeld(t, ui, screen, remote.ButtonLeft)
	f.Lift()

	// As a trackpad the screen moves the pointer, and a tap clicks where that is.
	ui.Press("id:remote-desktop-trackpad")
	screen.clear(t, ui, app)
	f = ui.Touch("id:session", mid)
	f.Move(core.Point{X: mid.X + 60, Y: mid.Y + 20})
	f.Lift()
	moved := strings.TrimSuffix(screen.waitInput(t, ui, "move "), " held 0")
	screen.clear(t, ui, app)
	ui.Touch("id:session", core.Point{X: mid.X - 50, Y: mid.Y - 30}).Lift()
	waitHeld(t, ui, screen, remote.ButtonLeft)
	if all := screen.all(); !slices.Contains(all, moved+" held 1") {
		t.Fatalf("a tap clicked at %q, away from the pointer at %q", all, moved)
	}

	// The key bar types text and sends shortcuts with a held modifier.
	ui.Press("id:remote-desktop-keyboard")
	ui.WaitFor("id:remote-desktop-keybar", 3*time.Second)
	ui.Type("id:remote-desktop-type", "hello")
	ui.Submit("id:remote-desktop-type")
	screen.waitInput(t, ui, "type hello")
	screen.reset()
	ui.Press("id:remote-desktop-mod-cmd")
	ui.Type("id:remote-desktop-type", "v")
	ui.Submit("id:remote-desktop-type")
	screen.waitInput(t, ui, "usage 0xe3 false")
	var keys []string
	for _, in := range screen.all() {
		if strings.HasPrefix(in, "usage ") {
			keys = append(keys, in)
		}
	}
	if got := strings.Join(keys, ", "); got != "usage 0xe3 true, usage 0x19 true, usage 0x19 false, usage 0xe3 false" {
		t.Fatalf("Command-V from the key bar reached the host as %q", got)
	}
}

func waitHeld(t *testing.T, ui *nsgotest.App, screen *fakeHostScreen, b remote.Buttons) {
	t.Helper()
	ui.WaitUntil(5*time.Second, func() bool {
		return slices.ContainsFunc(screen.all(), func(in string) bool { return strings.HasSuffix(in, fmt.Sprintf("held %d", b)) })
	})
}
