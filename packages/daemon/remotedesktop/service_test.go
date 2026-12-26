package remotedesktop

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type fakeBackend struct {
	mu       sync.Mutex
	screen   *image.RGBA
	screenOK string
	inputOK  string
	calls    []string
	inputErr error
}

func newFake(w, h int) *fakeBackend {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0x40
	}
	return &fakeBackend{screen: img, screenOK: protocol.RemoteDesktopPermGranted, inputOK: protocol.RemoteDesktopPermGranted}
}

func (f *fakeBackend) Supported() (bool, string) { return true, "" }
func (f *fakeBackend) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: 0, Width: f.screen.Bounds().Dx() / 2, Height: f.screen.Bounds().Dy() / 2, Scale: 2, Primary: true}, {ID: 1, X: 1000, Width: 100, Height: 100, Scale: 1}}
}
func (f *fakeBackend) Capture(protocol.RemoteDisplay) (*image.RGBA, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := image.NewRGBA(f.screen.Bounds())
	copy(out.Pix, f.screen.Pix)
	return out, nil
}
func (f *fakeBackend) Cursor() (int, int) { return 10, 5 }
func (f *fakeBackend) Permissions() (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.screenOK, f.inputOK
}
func (f *fakeBackend) RequestGrant(grant string) error { return f.record("grant " + grant) }
func (f *fakeBackend) record(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return f.inputErr
}
func (f *fakeBackend) MoveTo(x, y int, held string) error {
	return f.record("move " + itoa(x) + "," + itoa(y) + " " + held)
}
func (f *fakeBackend) Button(b string, down bool) error {
	if down {
		return f.record("down " + b)
	}
	return f.record("up " + b)
}
func (f *fakeBackend) Click(b string, n int) error { return f.record("click " + b + " " + itoa(n)) }
func (f *fakeBackend) Scroll(dx, dy int) error {
	return f.record("scroll " + itoa(dx) + "," + itoa(dy))
}
func (f *fakeBackend) Type(t string) error { return f.record("type " + t) }
func (f *fakeBackend) Key(k string, m []string, down, up bool) error {
	if up {
		k += " up"
	}
	return f.record("key " + k)
}
func (f *fakeBackend) paint(r image.Rectangle, c color.RGBA) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			f.screen.SetRGBA(x, y, c)
		}
	}
}
func (f *fakeBackend) callsSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func itoa(v int) string { return strconv.Itoa(v) }

type sink struct {
	ch     chan []byte
	closed atomic.Bool
}

func newSink() *sink { return &sink{ch: make(chan []byte, 64)} }

func (s *sink) send(b []byte) bool {
	if s.closed.Load() {
		return false
	}
	s.ch <- b
	return true
}

func (s *sink) next(t *testing.T) []byte {
	t.Helper()
	select {
	case b := <-s.ch:
		return b
	case <-time.After(3 * time.Second):
		t.Fatal("no frame")
		return nil
	}
}

func (s *sink) none(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case b := <-s.ch:
		t.Fatalf("unexpected message op %#x", b[0])
	case <-time.After(d):
	}
}

func newService(b Backend, enabled *atomic.Bool) (*Service, *[]int) {
	var mu sync.Mutex
	counts := &[]int{}
	s := New(Options{Backend: b, Enabled: enabled.Load, Interval: 5 * time.Millisecond, SessionsChanged: func(ss []protocol.RemoteDesktopSession) {
		mu.Lock()
		*counts = append(*counts, len(ss))
		mu.Unlock()
	}})
	return s, counts
}

func on() *atomic.Bool {
	var b atomic.Bool
	b.Store(true)
	return &b
}

func TestStartRefusedWhenDisabledOrWithoutGrant(t *testing.T) {
	var off atomic.Bool
	s, _ := newService(newFake(64, 64), &off)
	if _, err := s.Start(Owner{ClientID: "c", Send: newSink().send}, protocol.RemoteDesktopStartRequest{StreamID: 1}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	fb := newFake(64, 64)
	fb.screenOK = protocol.RemoteDesktopPermDenied
	s, _ = newService(fb, on())
	if _, err := s.Start(Owner{ClientID: "c", Send: newSink().send}, protocol.RemoteDesktopStartRequest{StreamID: 1}); !errors.Is(err, ErrNoScreenGrant) {
		t.Fatalf("no grant: %v", err)
	}
	if _, err := s.Start(Owner{ClientID: "c", Send: newSink().send}, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: 7}); err == nil {
		t.Fatal("unknown display started")
	}
}

func TestStreamSendsKeyFrameThenDirtyRectsWithinWindow(t *testing.T) {
	fb := newFake(256, 128)
	s, sessions := newService(fb, on())
	out := newSink()
	resp, err := s.Start(Owner{ClientID: "c", Name: "phone", Send: out.send}, protocol.RemoteDesktopStartRequest{StreamID: 9, MaxWidth: 128})
	if err != nil {
		t.Fatal(err)
	}
	if resp.FrameWidth != 128 || resp.FrameHeight != 64 || resp.Display.Width != 128 {
		t.Fatalf("resp %+v", resp)
	}
	f, err := protocol.DecodeRemoteDesktopFrame(out.next(t))
	if err != nil {
		t.Fatal(err)
	}
	if f.StreamID != 9 || f.Header.Seq != 1 || !f.Header.Key || len(f.Header.Rects) != 1 || f.Header.Width != 128 {
		t.Fatalf("first frame %+v", f.Header)
	}
	if _, err := jpeg.Decode(bytes.NewReader(f.JPEGs[0])); err != nil {
		t.Fatal(err)
	}
	// Cursor (10,5) in a 128x64-point display shown at 128x64.
	if f.Header.CursorX != 10 || f.Header.CursorY != 5 {
		t.Fatalf("cursor %d,%d", f.Header.CursorX, f.Header.CursorY)
	}
	// Nothing changes: no frame, even though the window has room.
	out.none(t, 50*time.Millisecond)

	fb.paint(image.Rect(0, 0, 20, 20), color.RGBA{255, 0, 0, 255})
	f, err = protocol.DecodeRemoteDesktopFrame(out.next(t))
	if err != nil {
		t.Fatal(err)
	}
	if f.Header.Seq != 2 || f.Header.Key || len(f.Header.Rects) != 1 || f.Header.Rects[0].X != 0 || f.Header.Rects[0].W != tileSize {
		t.Fatalf("dirty frame %+v", f.Header)
	}
	// Two frames unacked: the window is full, so a change waits.
	fb.paint(image.Rect(200, 100, 256, 128), color.RGBA{0, 255, 0, 255})
	out.none(t, 60*time.Millisecond)
	s.Ack("c", 9, 2)
	f, err = protocol.DecodeRemoteDesktopFrame(out.next(t))
	if err != nil || f.Header.Seq != 3 {
		t.Fatalf("after ack: %v %+v", err, f.Header)
	}
	if got := s.Sessions(); len(got) != 1 || got[0].ClientName != "phone" || got[0].StreamID != 9 {
		t.Fatalf("sessions %+v", got)
	}
	if err := s.Stop("c", 9); err != nil {
		t.Fatal(err)
	}
	if len(s.Sessions()) != 0 || (*sessions)[len(*sessions)-1] != 0 {
		t.Fatalf("sessions after stop %v", *sessions)
	}
	if err := s.Stop("c", 9); !errors.Is(err, ErrNoStream) {
		t.Fatalf("second stop %v", err)
	}
}

func TestInputMapsToDisplayInOrderAndReportsErrors(t *testing.T) {
	fb := newFake(256, 128)
	s, _ := newService(fb, on())
	out := newSink()
	if _, err := s.Start(Owner{ClientID: "c", Send: out.send}, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: 1}); err != nil {
		t.Fatal(err)
	}
	ins := []protocol.RemoteDesktopInput{
		{Kind: protocol.RemoteInputDown, X: 0, Y: 0, Button: protocol.RemoteButtonLeft},
		{Kind: protocol.RemoteInputMove, X: 0.5, Y: 0.5},
		{Kind: protocol.RemoteInputUp, X: 1, Y: 1, Button: protocol.RemoteButtonLeft},
		{Kind: protocol.RemoteInputClick, X: 2, Y: -1, Button: protocol.RemoteButtonRight, Clicks: 2},
		{Kind: protocol.RemoteInputScroll, X: 0, Y: 0, DY: 3},
		{Kind: protocol.RemoteInputText, Text: "hi"},
		{Kind: protocol.RemoteInputKey, Key: protocol.RemoteKeyEnter},
	}
	for _, in := range ins {
		in.StreamID = 1
		if err := s.Input("c", in); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"move 1000,0 ", "down left",
		"move 1050,50 left",
		"move 1099,99 left", "up left",
		"move 1099,0 ", "click right 2",
		"move 1000,0 ", "scroll 0,3",
		"type hi",
		"key enter",
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(fb.callsSnapshot()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	got := fb.callsSnapshot()
	if len(got) != len(want) {
		t.Fatalf("calls %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("call %d = %q, want %q (all %q)", i, got[i], want[i], got)
		}
	}
	if err := s.Input("other", protocol.RemoteDesktopInput{StreamID: 1, Kind: protocol.RemoteInputMove}); !errors.Is(err, ErrNoStream) {
		t.Fatalf("other client's input %v", err)
	}

	// Without the input grant an input fails at once rather than being dropped by the OS.
	out.next(t)
	s.Ack("c", 1, 1)
	fb.mu.Lock()
	fb.inputOK = protocol.RemoteDesktopPermDenied
	fb.mu.Unlock()
	s.inputMu.Lock()
	s.grantedAt = time.Time{}
	s.inputMu.Unlock()
	_ = s.Input("c", protocol.RemoteDesktopInput{StreamID: 1, Kind: protocol.RemoteInputMove})
	f, err := protocol.DecodeRemoteDesktopFrame(out.next(t))
	if err != nil || f.Header.InputError != ErrNoInputGrant.Error() {
		t.Fatalf("no grant frame %v %+v", err, f.Header)
	}
	s.Ack("c", 1, 2)
	fb.mu.Lock()
	fb.inputOK = protocol.RemoteDesktopPermGranted
	fb.mu.Unlock()
	s.inputMu.Lock()
	s.grantedAt = time.Time{}
	s.inputMu.Unlock()

	// A failing input shows up in a frame even when the screen is unchanged.
	fb.mu.Lock()
	fb.inputErr = errors.New("no accessibility grant")
	fb.mu.Unlock()
	_ = s.Input("c", protocol.RemoteDesktopInput{StreamID: 1, Kind: protocol.RemoteInputMove})
	f, err = protocol.DecodeRemoteDesktopFrame(out.next(t))
	if err != nil || f.Header.InputError != "no accessibility grant" || len(f.Header.Rects) != 0 {
		t.Fatalf("error frame %v %+v", err, f.Header)
	}
	s.StopAll("")
}

func TestStopAllTellsClientsAndStopClientIsQuiet(t *testing.T) {
	fb := newFake(64, 64)
	enabled := on()
	s, _ := newService(fb, enabled)
	a, b := newSink(), newSink()
	_, _ = s.Start(Owner{ClientID: "a", Send: a.send}, protocol.RemoteDesktopStartRequest{StreamID: 1})
	_, _ = s.Start(Owner{ClientID: "b", Send: b.send}, protocol.RemoteDesktopStartRequest{StreamID: 1})
	a.next(t)
	b.next(t)
	s.StopClient("a")
	if !s.ScreenWatched() {
		t.Fatal("the other client still watches")
	}
	a.none(t, 30*time.Millisecond)
	enabled.Store(false)
	s.StopAll("turned off")
	op, id, _, reason, err := protocol.DecodeRemoteDesktopControl(b.next(t))
	if err != nil || op != protocol.RemoteDesktopOpEnd || id != 1 || reason != "turned off" {
		t.Fatalf("end %#x %d %q %v", op, id, reason, err)
	}
	if len(s.Sessions()) != 0 || s.ScreenWatched() {
		t.Fatal("sessions left")
	}
}

func TestClosedSocketEndsStream(t *testing.T) {
	fb := newFake(64, 64)
	s, _ := newService(fb, on())
	out := newSink()
	_, _ = s.Start(Owner{ClientID: "c", Send: out.send}, protocol.RemoteDesktopStartRequest{StreamID: 1})
	out.next(t)
	out.closed.Store(true)
	s.Ack("c", 1, 1)
	fb.paint(image.Rect(0, 0, 8, 8), color.RGBA{1, 2, 3, 255})
	deadline := time.Now().Add(2 * time.Second)
	for len(s.Sessions()) != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(s.Sessions()) != 0 {
		t.Fatal("stream outlived its socket")
	}
}

func TestRequestGrant(t *testing.T) {
	b := newFake(80, 40)
	s := New(Options{Backend: b})
	for _, grant := range []string{protocol.RemoteDesktopGrantScreen, protocol.RemoteDesktopGrantInput, ""} {
		if err := s.RequestGrant(grant); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RequestGrant("camera"); err == nil {
		t.Error("an unknown grant was asked for")
	}
	if want := []string{"grant screen", "grant input", "grant "}; !slices.Equal(b.calls, want) {
		t.Errorf("asked %q, want %q", b.calls, want)
	}
	b.inputErr = errors.New("no System Settings here")
	if err := s.RequestGrant(protocol.RemoteDesktopGrantInput); !errors.Is(err, b.inputErr) {
		t.Errorf("RequestGrant hid the backend's error: %v", err)
	}
	if err := New(Options{Backend: unsupported{"no display"}}).RequestGrant(""); err != nil {
		t.Errorf("a host without a screen should answer with its status, not %v", err)
	}
}

// waitCalls returns the backend's calls once the last of them is want.
func waitCalls(t *testing.T, fb *fakeBackend, want string) []string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		calls := fb.callsSnapshot()
		if len(calls) > 0 && calls[len(calls)-1] == want {
			return calls
		}
		if time.Now().After(deadline) {
			t.Fatalf("calls %q, want them to end with %q", calls, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Whoever sits at the computer must not find a button or key held down by a client that is gone.
func TestEndOfStreamReleasesWhatItHolds(t *testing.T) {
	for _, c := range []struct {
		name          string
		press         protocol.RemoteDesktopInput
		pressed, want string
	}{
		{"button", protocol.RemoteDesktopInput{Kind: protocol.RemoteInputDown, X: 1, Y: 1, Button: protocol.RemoteButtonRight}, "down right", "up right"},
		{"key", protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: "a", Down: true}, "key a", "key a up"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fb := newFake(256, 128)
			s, _ := newService(fb, on())
			if _, err := s.Start(Owner{ClientID: "c", Send: newSink().send}, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: 1}); err != nil {
				t.Fatal(err)
			}
			c.press.StreamID = 1
			if err := s.Input("c", c.press); err != nil {
				t.Fatal(err)
			}
			waitCalls(t, fb, c.pressed)
			s.StopClient("c")
			waitCalls(t, fb, c.want)
		})
	}
	t.Run("nothing held", func(t *testing.T) {
		fb := newFake(256, 128)
		s, _ := newService(fb, on())
		if _, err := s.Start(Owner{ClientID: "c", Send: newSink().send}, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: 1}); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{protocol.RemoteInputDown, protocol.RemoteInputUp} {
			if err := s.Input("c", protocol.RemoteDesktopInput{StreamID: 1, Kind: kind, Button: protocol.RemoteButtonLeft}); err != nil {
				t.Fatal(err)
			}
		}
		before := waitCalls(t, fb, "up left")
		s.StopClient("c")
		time.Sleep(30 * time.Millisecond)
		if after := fb.callsSnapshot(); len(after) != len(before) {
			t.Fatalf("calls after the end: %q", after[len(before):])
		}
	})
}

// The first picture takes a while, and the host's user can turn remote desktop off during it.
func TestStartWhileRemoteDesktopIsTurnedOff(t *testing.T) {
	var asked atomic.Int32
	s := New(Options{Backend: newFake(64, 64), Enabled: func() bool { return asked.Add(1) == 1 }, Interval: 5 * time.Millisecond})
	if _, err := s.Start(Owner{ClientID: "c", Send: newSink().send}, protocol.RemoteDesktopStartRequest{StreamID: 1}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Start = %v, want %v", err, ErrDisabled)
	}
	if got := s.Sessions(); len(got) != 0 {
		t.Fatalf("the screen is still sent to %+v", got)
	}
}

// A stream that ends by itself while its client replaces it must leave the new one listed, or nothing can stop that any more.
func TestEndingStreamKeepsItsReplacement(t *testing.T) {
	fb := newFake(64, 64)
	s, _ := newService(fb, on())
	out := newSink()
	if _, err := s.Start(Owner{ClientID: "c", Send: out.send}, protocol.RemoteDesktopStartRequest{StreamID: 1}); err != nil {
		t.Fatal(err)
	}
	out.next(t)
	key := streamKey{client: "c", id: 1}
	replacement := &stream{key: key}
	s.mu.Lock()
	ending := s.streams[key]
	s.streams[key] = replacement
	s.mu.Unlock()
	out.closed.Store(true)
	fb.paint(image.Rect(0, 0, 8, 8), color.RGBA{1, 2, 3, 255})
	<-ending.done
	if s.get(key) != replacement {
		t.Fatal("the end of the old stream took the new one from the list")
	}
}
