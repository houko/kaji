package remotedesktop

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeWindows is a 200x100-point display at scale 2 with a window in front.
type fakeWindows struct {
	*fakeBackend
	wmu sync.Mutex
	// at is where the window is, empty while there is none.
	at       image.Rectangle
	restored int
	asked    image.Point
}

func (f *fakeWindows) FitWindow(_ protocol.RemoteDisplay, w, h int) (FittedWindow, error) {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	if f.at.Empty() {
		return nil, errNoWindow
	}
	f.asked = image.Pt(w, h)
	return f, nil
}

func (f *fakeWindows) Bounds() (image.Rectangle, bool) {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	return f.at, !f.at.Empty()
}

func (f *fakeWindows) Restore() {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	f.restored++
}

func (f *fakeWindows) move(r image.Rectangle) {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	f.at = r
}

func (f *fakeWindows) restores() int {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	return f.restored
}

func TestStreamOfAFittedWindow(t *testing.T) {
	b := &fakeWindows{fakeBackend: newFake(400, 200), at: image.Rect(20, 10, 60, 90)}
	// The window is red, what is around it is not.
	b.paint(image.Rect(40, 20, 120, 180), color.RGBA{R: 0xff, A: 0xff})
	s, _ := newService(b, on())
	if !s.CanFit() {
		t.Fatal("the backend can fit windows")
	}
	c := newSink()
	resp, err := s.Start(Owner{ClientID: "phone", Send: c.send}, protocol.RemoteDesktopStartRequest{StreamID: 1, FitWidth: 390, FitHeight: 780})
	if err != nil {
		t.Fatal(err)
	}
	if want := (protocol.RemoteDisplay{X: 20, Y: 10, Width: 40, Height: 80, Scale: 2, Primary: true}); resp.Display != want || resp.FrameWidth != 80 || resp.FrameHeight != 160 {
		t.Fatalf("started %+v, want %+v at 80x160", resp, want)
	}
	if b.asked != image.Pt(390, 780) {
		t.Fatalf("asked for %v", b.asked)
	}
	frame, err := protocol.DecodeRemoteDesktopFrame(c.next(t))
	if err != nil || frame.Header.Width != 80 || frame.Header.Height != 160 {
		t.Fatalf("frame %+v %v", frame.Header, err)
	}
	// The pointer, at 10,5, is off the window.
	if frame.Header.CursorX != -1 {
		t.Fatalf("cursor at %d,%d", frame.Header.CursorX, frame.Header.CursorY)
	}
	for _, raw := range frame.JPEGs {
		j, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if r, g, _, _ := j.At(j.Bounds().Min.X+2, j.Bounds().Min.Y+2).RGBA(); r>>8 < 0xc0 || g>>8 > 0x40 {
			t.Fatalf("the frame shows more than the window: %v %v", r>>8, g>>8)
		}
	}
	s.Ack("phone", 1, frame.Header.Seq)

	// A click in the middle of the picture is one in the middle of the window.
	if err := s.Input("phone", protocol.RemoteDesktopInput{StreamID: 1, Kind: protocol.RemoteInputClick, X: 0.5, Y: 0.5}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the click", func() bool {
		return strings.HasPrefix(strings.Join(b.callsSnapshot(), "|"), "move 40,50 |click left 1")
	})

	// The picture follows the window, and shows the whole display once the window is gone.
	b.move(image.Rect(100, 0, 200, 50))
	nextSize(t, s, c, 200, 100)
	b.move(image.Rectangle{})
	nextSize(t, s, c, 400, 200)

	if b.restores() != 0 {
		t.Fatal("the window went back while the stream runs")
	}
	if err := s.Stop("phone", 1); err != nil {
		t.Fatal(err)
	}
	if n := b.restores(); n != 1 {
		t.Fatalf("the window went back %d times", n)
	}
}

func TestOneFittedWindowAtATime(t *testing.T) {
	b := &fakeWindows{fakeBackend: newFake(400, 200), at: image.Rect(20, 10, 60, 90)}
	s, _ := newService(b, on())
	fit := protocol.RemoteDesktopStartRequest{StreamID: 1, FitWidth: 390, FitHeight: 780}
	first, whole, second := newSink(), newSink(), newSink()
	if _, err := s.Start(Owner{ClientID: "phone", Send: first.send}, fit); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(Owner{ClientID: "desk", Send: whole.send}, protocol.RemoteDesktopStartRequest{StreamID: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(Owner{ClientID: "tablet", Send: second.send}, fit); err != nil {
		t.Fatal(err)
	}
	if b.restores() != 1 {
		t.Fatal("the first phone's window did not go back before the second fitted it")
	}
	var clients []string
	for _, v := range s.Sessions() {
		clients = append(clients, v.ClientID)
	}
	if strings.Join(clients, " ") != "desk tablet" {
		t.Fatalf("still running: %v", clients)
	}
	s.StopAll("")
	if b.restores() != 2 {
		t.Fatal("the second window did not go back")
	}
}

func TestStartWithoutAWindowToFit(t *testing.T) {
	fit := protocol.RemoteDesktopStartRequest{StreamID: 1, FitWidth: 390, FitHeight: 780}
	plain, _ := newService(newFake(400, 200), on())
	if _, err := plain.Start(Owner{ClientID: "a", Send: newSink().send}, fit); err != errNoFit || plain.CanFit() {
		t.Fatalf("a backend without windows: %v", err)
	}
	b := &fakeWindows{fakeBackend: newFake(400, 200)}
	s, _ := newService(b, on())
	if _, err := s.Start(Owner{ClientID: "a", Send: newSink().send}, fit); err != errNoWindow {
		t.Fatalf("no window in front: %v", err)
	}
	b.inputOK = protocol.RemoteDesktopPermDenied
	if _, err := s.Start(Owner{ClientID: "a", Send: newSink().send}, fit); err != ErrNoInputGrant {
		t.Fatalf("without the grant: %v", err)
	}
}

func TestFitSize(t *testing.T) {
	for _, c := range []struct {
		name       string
		w, h       int
		room, want image.Point
	}{
		{"phone on a large display", 390, 780, image.Pt(3000, 2000), image.Pt(780, 1560)},
		{"phone on a laptop", 390, 780, image.Pt(1512, 900), image.Pt(450, 900)},
		{"phone on its side", 780, 390, image.Pt(1512, 900), image.Pt(1512, 756)},
		{"small phone", 200, 400, image.Pt(3000, 2000), image.Pt(640, 1280)},
		{"tablet", 1000, 1300, image.Pt(3000, 2000), image.Pt(1200, 1560)},
	} {
		if got := fitSize(c.w, c.h, c.room); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	room := image.Rect(0, 25, 1512, 925)
	if got, want := fitPlace(image.Rect(1200, 100, 1500, 400), image.Pt(450, 900), room), image.Rect(1062, 25, 1512, 925); got != want {
		t.Errorf("placed at %v, want %v", got, want)
	}
}

// nextSize acks frames until one of w by h comes.
func nextSize(t *testing.T, s *Service, c *sink, w, h int) {
	t.Helper()
	for range 20 {
		f, err := protocol.DecodeRemoteDesktopFrame(c.next(t))
		if err != nil {
			t.Fatal(err)
		}
		s.Ack("phone", 1, f.Header.Seq)
		if f.Header.Width == w && f.Header.Height == h {
			return
		}
	}
	t.Fatalf("no frame of %dx%d", w, h)
}
