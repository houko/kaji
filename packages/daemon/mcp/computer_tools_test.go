package mcp

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeScreen is a 2560x1600 pixel capture of a 1280x800 point display that records the input it gets.
type fakeScreen struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeScreen) Supported() (bool, string) { return true, "" }
func (f *fakeScreen) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: 1, Width: 1280, Height: 800, Scale: 2, Primary: true}, {ID: 2, X: 1280, Width: 2560, Height: 1440, Scale: 1}}
}
func (f *fakeScreen) Capture(d protocol.RemoteDisplay) (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, int(float64(d.Width)*d.Scale), int(float64(d.Height)*d.Scale))), nil
}
func (f *fakeScreen) Cursor() (int, int) { return 100, 50 }
func (f *fakeScreen) Permissions() (string, string) {
	return protocol.RemoteDesktopPermGranted, protocol.RemoteDesktopPermGranted
}
func (*fakeScreen) RequestGrant(string) error { return nil }
func (f *fakeScreen) rec(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return nil
}
func (f *fakeScreen) MoveTo(x, y int, held string) error {
	return f.rec("move " + itoa(x) + "," + itoa(y) + " " + held)
}
func (f *fakeScreen) Button(b string, down bool) error {
	if down {
		return f.rec("down " + b)
	}
	return f.rec("up " + b)
}
func (f *fakeScreen) Click(b string, n int) error { return f.rec("click " + b + " " + itoa(n)) }
func (f *fakeScreen) Scroll(dx, dy int) error     { return f.rec("scroll " + itoa(dx) + "," + itoa(dy)) }
func (f *fakeScreen) Key(k string, m []string, _, _ bool) error {
	return f.rec("key " + strings.Join(append(append([]string{}, m...), k), "+"))
}
func (f *fakeScreen) Type(t string) error { return f.rec("type " + t) }
func (f *fakeScreen) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func itoa(v int) string {
	if v < 0 {
		return "-" + itoa(-v)
	}
	if v < 10 {
		return string(rune('0' + v))
	}
	return itoa(v/10) + string(rune('0'+v%10))
}

// fakePhone is a phone attached to that computer.
type fakePhone struct{ fakeScreen }

const phoneID = protocol.FirstDeviceDisplayID

func (*fakePhone) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: phoneID, Width: 1080, Height: 2160, Scale: 1, Name: "Pixel 3 XL"}}
}
func (f *fakePhone) Screen(id int) remotedesktop.DeviceScreen { return phoneScreen{f} }

type phoneScreen struct{ f *fakePhone }

func (phoneScreen) Capture() (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, 1080, 2160)), nil
}
func (s phoneScreen) Input(in protocol.RemoteDesktopInput) error {
	return s.f.rec(fmt.Sprintf("%s %.2f,%.2f %s%s", in.Kind, in.X, in.Y, in.Key, in.Text))
}

type computerRig struct {
	phone   *fakePhone
	srv     *Server
	am      *session.Manager
	screen  *fakeScreen
	svc     *remotedesktop.Service
	enabled *atomic.Bool
}

func newComputerRig(t *testing.T) *computerRig {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mock := providers.NewMockProvider()
	mock.StepDelay = 0
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(mock)
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	r := &computerRig{am: am, phone: &fakePhone{}, screen: &fakeScreen{}, enabled: &atomic.Bool{}}
	r.svc = remotedesktop.New(remotedesktop.Options{Backend: r.screen, Devices: r.phone, SessionsEnabled: r.enabled.Load})
	r.srv = NewServer(st, am, git.NewService(), ExtendedDeps{Ops: &fakeOps{}, Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{} }, Computer: computerService{r.svc}})
	return r
}

// computerService serves the tools from a remote desktop service, as the daemon does.
type computerService struct{ s *remotedesktop.Service }

func (c computerService) Displays(a remotedesktop.Controller) ([]protocol.RemoteDisplay, error) {
	return c.s.SessionDisplays(a)
}
func (c computerService) Screenshot(a remotedesktop.Controller, id int) (remotedesktop.SessionShot, error) {
	return c.s.SessionScreenshot(a, id)
}
func (c computerService) Input(a remotedesktop.Controller, id int, in protocol.RemoteDesktopInput) error {
	return c.s.SessionInput(a, id, in)
}
func (c computerService) CanReadControls() bool { return c.s.CanReadControls() }
func (c computerService) Controls(a remotedesktop.Controller, app, search string, menus bool) (remotedesktop.ControlList, error) {
	return c.s.SessionControls(a, app, search, menus)
}
func (c computerService) ControlDo(a remotedesktop.Controller, n int, action string) error {
	return c.s.SessionControlDo(a, n, action)
}
func (c computerService) ControlText(a remotedesktop.Controller, n int, text string) error {
	return c.s.SessionControlText(a, n, text)
}

func callTool(t *testing.T, cs *sdkmcp.ClientSession, name string, args map[string]any) *sdkmcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func resultText(res *sdkmcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestComputerToolsRefuseWhileComputerUseIsOff(t *testing.T) {
	r := newComputerRig(t)
	caller, err := r.am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, r.srv, caller.ID)
	for name, args := range map[string]map[string]any{"computer_displays": nil, "computer_screenshot": nil, "computer_click": {"x": 1, "y": 1}, "computer_type": {"text": "hi"}} {
		res := callTool(t, cs, name, args)
		if !res.IsError || !strings.Contains(resultText(res), "computer use is disabled in Kaji settings on this computer") {
			t.Fatalf("%s while off: %v %q", name, res.IsError, resultText(res))
		}
	}
	if calls := r.screen.snapshot(); len(calls) != 0 {
		t.Fatalf("the OS got %q", calls)
	}
}

func TestComputerToolsScreenshotAndClickInScreenshotPixels(t *testing.T) {
	r := newComputerRig(t)
	r.enabled.Store(true)
	caller, err := r.am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Release helper"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, r.srv, caller.ID)

	// The second display is 2560x1440 points, so its screenshot is fitted into 1280x720.
	res := callTool(t, cs, "computer_screenshot", map[string]any{"displayId": 2})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	var img *sdkmcp.ImageContent
	for _, c := range res.Content {
		if ic, ok := c.(*sdkmcp.ImageContent); ok {
			img = ic
		}
	}
	if img == nil || img.MIMEType != "image/jpeg" {
		t.Fatalf("no JPEG in %+v", res.Content)
	}
	pic, err := jpeg.Decode(bytes.NewReader(img.Data))
	if err != nil {
		t.Fatal(err)
	}
	if b := pic.Bounds(); b.Dx() != 1280 || b.Dy() != 720 {
		t.Fatalf("screenshot is %v", b)
	}
	if text := resultText(res); !strings.Contains(text, "1280x720 pixels") || !strings.Contains(text, "pixels of the latest computer_screenshot") {
		t.Fatalf("screenshot text %q", text)
	}
	if ss := r.svc.Sessions(); len(ss) != 1 || ss[0].SessionID != caller.ID || ss[0].ClientName != "Release helper" {
		t.Fatalf("sessions %+v", ss)
	}

	// The middle of that screenshot is the middle of the display, which starts at x=1280.
	if res := callTool(t, cs, "computer_click", map[string]any{"displayId": 2, "x": 639.5, "y": 359.5, "button": "right"}); res.IsError {
		t.Fatal(resultText(res))
	}
	if res := callTool(t, cs, "computer_key", map[string]any{"key": "c", "modifiers": []string{"cmd"}}); res.IsError {
		t.Fatal(resultText(res))
	}
	if res := callTool(t, cs, "computer_type", map[string]any{"text": "hello"}); res.IsError {
		t.Fatal(resultText(res))
	}
	want := []string{"move 2560,720 ", "click right 1", "key cmd+c", "type hello"}
	if got := r.screen.snapshot(); !slices.Equal(got, want) {
		t.Fatalf("calls %q, want %q", got, want)
	}
	if res := callTool(t, cs, "computer_click", map[string]any{"displayId": 2, "x": 1300, "y": 10}); !res.IsError {
		t.Fatal("a click off the screenshot went through")
	}
}

func TestComputerToolsShutOutAnSessionTheUserStopped(t *testing.T) {
	r := newComputerRig(t)
	r.enabled.Store(true)
	caller, err := r.am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, r.srv, caller.ID)
	if res := callTool(t, cs, "computer_move", map[string]any{"x": 10, "y": 10}); res.IsError {
		t.Fatal(resultText(res))
	}
	r.svc.StopAll("remote control was ended on this computer")
	res := callTool(t, cs, "computer_screenshot", nil)
	if !res.IsError || !strings.Contains(resultText(res), "the user ended this session's control of the computer") {
		t.Fatalf("after Disconnect: %v %q", res.IsError, resultText(res))
	}
	r.enabled.Store(false)
	r.svc.SessionsTurnedOff()
	r.enabled.Store(true)
	if res := callTool(t, cs, "computer_screenshot", nil); res.IsError {
		t.Fatalf("after turning computer use off and on: %q", resultText(res))
	}
}

func TestComputerToolsOperateAnAttachedDevice(t *testing.T) {
	r := newComputerRig(t)
	r.enabled.Store(true)
	caller, err := r.am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, r.srv, caller.ID)
	call := func(name string, args map[string]any) string {
		t.Helper()
		res := callTool(t, cs, name, args)
		if res.IsError {
			t.Fatalf("%s: %s", name, resultText(res))
		}
		return resultText(res)
	}
	if text := call("computer_displays", nil); !strings.Contains(text, "display 1000: Pixel 3 XL, 1080x2160 pixels") || !strings.Contains(text, "display 1: 1280x800 points") {
		t.Fatalf("displays: %q", text)
	}
	// The picture is 640 by 1280.
	if text := call("computer_screenshot", map[string]any{"displayId": phoneID}); !strings.Contains(text, "640x1280 pixels") {
		t.Fatalf("screenshot: %q", text)
	}
	call("computer_click", map[string]any{"displayId": phoneID, "x": 639, "y": 0})
	call("computer_type", map[string]any{"displayId": phoneID, "text": "hi"})
	call("computer_key", map[string]any{"displayId": phoneID, "key": "escape"})
	if got, want := r.phone.snapshot(), []string{"click 1.00,0.00 ", "text 0.00,0.00 hi", "key 0.00,0.00 escape"}; !slices.Equal(got, want) {
		t.Fatalf("the phone got %q, want %q", got, want)
	}
	if got := r.screen.snapshot(); len(got) != 0 {
		t.Fatalf("the computer got %q", got)
	}
}
