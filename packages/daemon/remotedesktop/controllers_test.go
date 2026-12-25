package remotedesktop

import (
	"bytes"
	"errors"
	"image/jpeg"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type sessionRig struct {
	s       *Service
	fake    *fakeBackend
	enabled *atomic.Bool
	mu      sync.Mutex
	seen    [][]protocol.RemoteDesktopSession
}

func newSessionRig(t *testing.T, idle time.Duration) *sessionRig {
	t.Helper()
	r := &sessionRig{fake: newFake(3200, 2000), enabled: on()}
	r.s = New(Options{Backend: r.fake, Enabled: func() bool { return false }, SessionsEnabled: r.enabled.Load, SessionIdle: idle,
		SessionsChanged: func(ss []protocol.RemoteDesktopSession) {
			r.mu.Lock()
			r.seen = append(r.seen, ss)
			r.mu.Unlock()
		}})
	return r
}

func (r *sessionRig) last() []protocol.RemoteDesktopSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.seen) == 0 {
		return nil
	}
	return r.seen[len(r.seen)-1]
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSessionScreenshotIsScaledToItsLongerSide(t *testing.T) {
	r := newSessionRig(t, time.Minute)
	shot, err := r.s.SessionScreenshot(Controller{ID: "ag1", Name: "Architect"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The primary display is 1600x1000 points captured at 2x; the session sees it fitted into 1280 pixels.
	if shot.Width != 1280 || shot.Height != 800 {
		t.Fatalf("screenshot is %dx%d", shot.Width, shot.Height)
	}
	img, err := jpeg.Decode(bytes.NewReader(shot.JPEG))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 1280 || b.Dy() != 800 {
		t.Fatalf("JPEG is %v", b)
	}
	// The fake pointer at (10, 5) points of a 1600x1000 display.
	if shot.CursorX != 8 || shot.CursorY != 4 {
		t.Fatalf("cursor at %d,%d", shot.CursorX, shot.CursorY)
	}
	ss := r.s.Sessions()
	if len(ss) != 1 || ss[0].SessionID != "ag1" || ss[0].ClientName != "Architect" || ss[0].StreamID != 0 {
		t.Fatalf("sessions %+v", ss)
	}
}

func TestSessionInputMapsScreenshotPixelsToTheDisplay(t *testing.T) {
	r := newSessionRig(t, time.Minute)
	a := Controller{ID: "ag1", Name: "Architect"}
	if err := r.s.SessionInput(a, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 640, Y: 400, Clicks: 2}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.SessionInput(a, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputMove, X: 1279, Y: 799}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.SessionInput(a, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: "c", Modifiers: []string{protocol.RemoteModMeta}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"move 800,500 ", "click left 2", "move 1599,999 ", "key c"}
	if got := r.fake.callsSnapshot(); !slices.Equal(got, want) {
		t.Fatalf("calls %q, want %q", got, want)
	}
	if err := r.s.SessionInput(a, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 1280, Y: 10}); err == nil {
		t.Fatal("a click off the screenshot went through")
	}
	if err := r.s.SessionInput(a, 7, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick}); err == nil {
		t.Fatal("a click on a missing display went through")
	}
}

func TestSessionRefusedWhileOffOrWithoutGrant(t *testing.T) {
	r := newSessionRig(t, time.Minute)
	a := Controller{ID: "ag1", Name: "Architect"}
	r.enabled.Store(false)
	if _, err := r.s.SessionScreenshot(a, 0); !errors.Is(err, ErrSessionsDisabled) {
		t.Fatalf("screenshot while off: %v", err)
	}
	if _, err := r.s.SessionDisplays(a); !errors.Is(err, ErrSessionsDisabled) {
		t.Fatalf("displays while off: %v", err)
	}
	r.enabled.Store(true)
	r.fake.mu.Lock()
	r.fake.screenOK, r.fake.inputOK = protocol.RemoteDesktopPermDenied, protocol.RemoteDesktopPermDenied
	r.fake.mu.Unlock()
	if _, err := r.s.SessionScreenshot(a, 0); !errors.Is(err, ErrNoScreenGrant) {
		t.Fatalf("screenshot without the grant: %v", err)
	}
	if err := r.s.SessionInput(a, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 1, Y: 1}); !errors.Is(err, ErrNoInputGrant) {
		t.Fatalf("click without the grant: %v", err)
	}
	if len(r.fake.callsSnapshot()) != 0 {
		t.Fatalf("the OS got %q", r.fake.callsSnapshot())
	}
}

func TestSessionSessionEndsWhenIdle(t *testing.T) {
	r := newSessionRig(t, 40*time.Millisecond)
	if _, err := r.s.SessionScreenshot(Controller{ID: "ag1", Name: "Architect"}, 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the idle session's control to end", func() bool { return len(r.s.Sessions()) == 0 && len(r.last()) == 0 })
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.seen) != 2 || len(r.seen[0]) != 1 || r.seen[0][0].ClientName != "Architect" {
		t.Fatalf("announced %+v", r.seen)
	}
}

func TestStopAllShutsSessionsOutUntilComputerUseIsTurnedOffAndOn(t *testing.T) {
	r := newSessionRig(t, time.Minute)
	a, b := Controller{ID: "ag1", Name: "Architect"}, Controller{ID: "ag2", Name: "Auditor"}
	if _, err := r.s.SessionScreenshot(a, 0); err != nil {
		t.Fatal(err)
	}
	r.s.StopAll("remote control was ended on this computer")
	if ss := r.s.Sessions(); len(ss) != 0 {
		t.Fatalf("sessions after StopAll: %+v", ss)
	}
	waitFor(t, "the end to be announced", func() bool { return len(r.last()) == 0 })
	if _, err := r.s.SessionScreenshot(a, 0); !errors.Is(err, ErrSessionBlocked) {
		t.Fatalf("the stopped session: %v", err)
	}
	if err := r.s.SessionInput(a, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: "x"}); !errors.Is(err, ErrSessionBlocked) {
		t.Fatalf("the stopped session typing: %v", err)
	}
	// A session that was not operating the computer then is not shut out.
	if _, err := r.s.SessionScreenshot(b, 0); err != nil {
		t.Fatalf("another session: %v", err)
	}
	// Turning remote desktop's streams off leaves sessions alone.
	r.s.StopStreams("remote desktop was turned off on this computer")
	if ss := r.s.Sessions(); len(ss) != 1 || ss[0].SessionID != "ag2" {
		t.Fatalf("sessions after StopStreams: %+v", ss)
	}
	r.enabled.Store(false)
	r.s.SessionsTurnedOff()
	if ss := r.s.Sessions(); len(ss) != 0 {
		t.Fatalf("sessions after turning computer use off: %+v", ss)
	}
	r.enabled.Store(true)
	if _, err := r.s.SessionScreenshot(a, 0); err != nil {
		t.Fatalf("the stopped session after turning computer use off and on: %v", err)
	}
}

// Disconnect stops a bot, not just the session that was operating: the same bot's session in another chat is refused too, and another bot or session is not.
func TestStopAllBlocksTheBotAcrossItsSessions(t *testing.T) {
	r := newSessionRig(t, time.Minute)
	group := Controller{ID: "se-group", Name: "Architect", Owner: "bot:architect"}
	if _, err := r.s.SessionScreenshot(group, 0); err != nil {
		t.Fatal(err)
	}
	r.s.StopAll("ended on this computer")
	home := Controller{ID: "se-home", Name: "Architect", Owner: "bot:architect"}
	if err := r.s.SessionInput(home, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: "x"}); !errors.Is(err, ErrSessionBlocked) {
		t.Fatalf("the same bot's other session got %v", err)
	}
	if err := r.s.SessionInput(Controller{ID: "se-other", Owner: "bot:auditor"}, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: "y"}); err != nil {
		t.Fatalf("another bot got %v", err)
	}
	if err := r.s.SessionInput(Controller{ID: "se-plain"}, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: "z"}); err != nil {
		t.Fatalf("a session of no bot got %v", err)
	}
}

// Once StopAll returns, a session typing as fast as it can gets no further input through and does not show as in control again.
func TestStopAllWinsAgainstAnSessionInTheMiddleOfInput(t *testing.T) {
	for range 50 {
		r := newSessionRig(t, time.Minute)
		a := Controller{ID: "ag1", Name: "Architect"}
		if _, err := r.s.SessionScreenshot(a, 0); err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = r.s.SessionInput(a, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: "x"})
			}
		}()
		time.Sleep(time.Millisecond)
		r.s.StopAll("ended on this computer")
		after := len(r.fake.callsSnapshot())
		time.Sleep(5 * time.Millisecond)
		close(stop)
		<-done
		if n := len(r.fake.callsSnapshot()); n != after {
			t.Fatalf("%d inputs reached the OS after StopAll returned", n-after)
		}
		if ss := r.s.Sessions(); len(ss) != 0 {
			t.Fatalf("the stopped session shows as in control: %+v", ss)
		}
	}
}
