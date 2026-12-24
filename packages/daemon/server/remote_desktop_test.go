//go:build unix && !ios && !android

package server_test

import (
	"context"
	"encoding/json"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeScreen is a 200x100-point display at scale 1 that records input.
type fakeScreen struct {
	mu    sync.Mutex
	moves [][2]int
	texts []string
}

func (*fakeScreen) Supported() (bool, string) { return true, "" }
func (*fakeScreen) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: 0, Width: 200, Height: 100, Scale: 1, Primary: true}}
}
func (*fakeScreen) Capture(protocol.RemoteDisplay) (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, 200, 100)), nil
}
func (*fakeScreen) Cursor() (int, int) { return 0, 0 }
func (*fakeScreen) Permissions() (string, string) {
	return protocol.RemoteDesktopPermGranted, protocol.RemoteDesktopPermGranted
}
func (*fakeScreen) RequestGrant(string) error { return nil }
func (f *fakeScreen) MoveTo(x, y int, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moves = append(f.moves, [2]int{x, y})
	return nil
}
func (*fakeScreen) Button(string, bool) error              { return nil }
func (*fakeScreen) Click(string, int) error                { return nil }
func (*fakeScreen) Scroll(int, int) error                  { return nil }
func (*fakeScreen) Key(string, []string, bool, bool) error { return nil }
func (f *fakeScreen) Type(t string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.texts = append(f.texts, t)
	return nil
}

func TestRemoteDesktopOverTheSocket(t *testing.T) {
	screen := &fakeScreen{}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	events := make(chan protocol.RemoteDesktopStatus, 16)
	host := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		if sm.Type == protocol.MsgRemoteDesktopSessionsEvent {
			var st protocol.RemoteDesktopStatus
			if json.Unmarshal(sm.Data, &st) == nil {
				events <- st
			}
		}
	}})
	if err := host.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	phone := client.New(client.Options{URL: d.WSURL(), ClientName: "Test Phone"}, client.EventHandlers{})
	if err := phone.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer phone.Close()
	if !phone.ServerInfo().Features.RemoteDesktop {
		t.Fatal("feature not advertised")
	}

	st, err := phone.RemoteDesktopStatus(ctx)
	if err != nil || !st.Supported || st.Enabled || len(st.Displays) != 1 {
		t.Fatalf("status %+v %v", st, err)
	}
	if _, err := phone.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{}); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("start while off: %v", err)
	}

	cfg, err := host.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := host.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	stream, err := phone.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{MaxWidth: 100})
	if err != nil {
		t.Fatal(err)
	}
	if stream.Info.FrameWidth != 100 || stream.Info.FrameHeight != 50 {
		t.Fatalf("start %+v", stream.Info)
	}
	select {
	case ev := <-events:
		if len(ev.Sessions) != 1 || ev.Sessions[0].ClientName != "Test Phone" {
			t.Fatalf("sessions event %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("no sessions event")
	}
	f := <-stream.Frames()
	if !f.Header.Key || f.Header.Seq != 1 || len(f.JPEGs) != 1 {
		t.Fatalf("frame %+v", f.Header)
	}
	if err := stream.Ack(ctx, f.Header.Seq); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		_ = stream.Input(ctx, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputMove, X: float64(i) / 19, Y: 0.5})
	}
	_ = stream.Input(ctx, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: "hello"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		screen.mu.Lock()
		n, texts := len(screen.moves), len(screen.texts)
		screen.mu.Unlock()
		if n == 20 && texts == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("applied %d moves, %d texts", n, texts)
		}
		time.Sleep(10 * time.Millisecond)
	}
	screen.mu.Lock()
	for i, m := range screen.moves {
		if want := (199*i + 9) / 19; m[0] != want && m[0] != want+1 && m[0] != want-1 || m[1] != 50 {
			t.Fatalf("move %d = %v out of order or misplaced (%v)", i, m, screen.moves)
		}
		if i > 0 && m[0] < screen.moves[i-1][0] {
			t.Fatalf("moves out of order: %v", screen.moves)
		}
	}
	screen.mu.Unlock()

	// The host ends every session from its notice.
	if err := host.StopAllRemoteDesktop(ctx); err != nil {
		t.Fatal(err)
	}
	for range stream.Frames() {
	}
	if !strings.Contains(stream.Reason(), "ended on this computer") {
		t.Fatalf("end reason %q", stream.Reason())
	}
	if stream, err = phone.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{}); err != nil {
		t.Fatal(err)
	}

	// Turning it off on the host ends the stream with a reason.
	cfg.RemoteDesktop = false
	if _, err := host.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	for range stream.Frames() {
	}
	if !strings.Contains(stream.Reason(), "turned off") {
		t.Fatalf("end reason %q", stream.Reason())
	}
}
