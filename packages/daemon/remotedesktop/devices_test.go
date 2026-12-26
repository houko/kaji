package remotedesktop

import (
	"errors"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakePhone is one attached phone; block holds an input until it is closed.
type fakePhone struct {
	mu     sync.Mutex
	w, h   int
	gone   bool
	inputs []protocol.RemoteDesktopInput
	block  chan struct{}
}

func (p *fakePhone) Displays() []protocol.RemoteDisplay {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return nil
	}
	return []protocol.RemoteDisplay{{ID: protocol.FirstDeviceDisplayID, Width: p.w, Height: p.h, Scale: 1, Name: "Pixel"}}
}

func (p *fakePhone) Screen(id int) DeviceScreen {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone || id != protocol.FirstDeviceDisplayID {
		return nil
	}
	return p
}

func (p *fakePhone) Capture() (*image.RGBA, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return image.NewRGBA(image.Rect(0, 0, p.w, p.h)), nil
}

func (p *fakePhone) Input(in protocol.RemoteDesktopInput) error {
	if p.block != nil {
		<-p.block
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inputs = append(p.inputs, in)
	return nil
}

func (p *fakePhone) took() []protocol.RemoteDesktopInput {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]protocol.RemoteDesktopInput(nil), p.inputs...)
}

// noScreen is a machine without a screen, as a server.
type noScreen struct{ unsupported }

func TestDeviceStream(t *testing.T) {
	phone := &fakePhone{w: 400, h: 800, block: make(chan struct{})}
	backend := newFake(200, 100)
	// The grants are for the machine's own screen.
	backend.screenOK, backend.inputOK = protocol.RemoteDesktopPermDenied, protocol.RemoteDesktopPermDenied
	enabled := on()
	s := New(Options{Backend: backend, Devices: phone, Enabled: enabled.Load, Interval: 5 * time.Millisecond})
	out := newSink()
	owner := Owner{ClientID: "c", Send: out.send}
	if st := s.Status(); len(st.Displays) != 3 || st.Displays[2].Name != "Pixel" {
		t.Fatalf("status = %+v", st)
	}
	if _, err := s.Start(owner, protocol.RemoteDesktopStartRequest{StreamID: 1}); !errors.Is(err, ErrNoScreenGrant) {
		t.Fatalf("the machine's screen without its grant: %v", err)
	}
	resp, err := s.Start(owner, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: protocol.FirstDeviceDisplayID})
	if err != nil || resp.FrameWidth != 400 || resp.FrameHeight != 800 || resp.Display.Name != "Pixel" {
		t.Fatalf("start = %+v, %v", resp, err)
	}
	defer s.Stop("c", 1)
	if s.ScreenWatched() {
		t.Fatal("a phone's screen counts as the computer's")
	}
	frame, err := protocol.DecodeRemoteDesktopFrame(out.next(t))
	if err != nil || frame.Header.CursorX != -1 {
		t.Fatalf("frame = %+v, %v", frame.Header, err)
	}
	// Scrolls that pile up while the phone is busy become one, and order is kept.
	send := func(in protocol.RemoteDesktopInput) {
		t.Helper()
		in.StreamID = 1
		if err := s.Input("c", in); err != nil {
			t.Fatal(err)
		}
	}
	send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 0.25, Y: 0.5})
	for range 5 {
		send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputScroll, DY: 2})
	}
	send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: "enter"})
	close(phone.block)
	deadline := time.Now().Add(3 * time.Second)
	for len(phone.took()) < 3 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	got := phone.took()
	if len(got) < 3 || got[0].X != 0.25 || got[len(got)-1].Key != "enter" {
		t.Fatalf("inputs = %+v", got)
	}
	dy := 0
	for _, in := range got[1 : len(got)-1] {
		dy += in.DY
	}
	if dy != 10 || len(got) != 3 {
		t.Fatalf("scrolled %d lines in %d inputs", dy, len(got)-2)
	}
	if calls := backend.callsSnapshot(); len(calls) != 0 {
		t.Fatalf("the computer got the phone's inputs: %v", calls)
	}
	// Unplugged, the stream says so.
	phone.mu.Lock()
	phone.gone = true
	phone.mu.Unlock()
	for {
		op, _, _, reason, err := protocol.DecodeRemoteDesktopControl(out.next(t))
		if err == nil && op == protocol.RemoteDesktopOpEnd {
			if !strings.Contains(reason, "not attached") {
				t.Fatalf("ended with %q", reason)
			}
			break
		}
	}
	if _, err := s.Start(owner, protocol.RemoteDesktopStartRequest{StreamID: 2, DisplayID: protocol.FirstDeviceDisplayID}); !errors.Is(err, errDeviceGone) {
		t.Fatalf("start on a phone that is gone: %v", err)
	}
	enabled.Store(false)
	phone.gone = false
	if _, err := s.Start(owner, protocol.RemoteDesktopStartRequest{StreamID: 3, DisplayID: protocol.FirstDeviceDisplayID}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("start while remote desktop is off: %v", err)
	}
}

func TestSessionOnDevice(t *testing.T) {
	phone := &fakePhone{w: 1280, h: 640}
	s := New(Options{Backend: noScreen{unsupported{"no screen here"}}, Devices: phone, SessionsEnabled: func() bool { return true }})
	defer s.StopAll("done")
	a := Controller{ID: "s1"}
	ds, err := s.SessionDisplays(a)
	if err != nil || len(ds) != 1 {
		t.Fatalf("displays = %+v, %v", ds, err)
	}
	// The phone was turned after it was listed, so the picture is upright and points refer to it.
	phone.mu.Lock()
	phone.w, phone.h = 640, 1280
	phone.mu.Unlock()
	shot, err := s.SessionScreenshot(a, 0)
	if err != nil || shot.Width != 640 || shot.Height != 1280 || shot.CursorX != -1 {
		t.Fatalf("shot = %dx%d, %v", shot.Width, shot.Height, err)
	}
	if err := s.SessionInput(a, ds[0].ID, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 639, Y: 1279}); err != nil {
		t.Fatal(err)
	}
	if got := phone.took(); len(got) != 1 || got[0].X != 1 || got[0].Y != 1 {
		t.Fatalf("inputs = %+v", got)
	}
	phone.gone = true
	if _, err := s.SessionDisplays(a); err == nil || !strings.Contains(err.Error(), "no screen here") {
		t.Fatalf("no display at all: %v", err)
	}
	if _, err := s.SessionScreenshot(a, ds[0].ID); err == nil || !strings.Contains(err.Error(), "computer_displays") {
		t.Fatalf("a phone that is gone: %v", err)
	}
}
