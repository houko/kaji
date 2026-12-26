//go:build unix && !ios && !android

package server

import (
	"context"
	"image"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// stillScreen is a display that never changes and that nobody touches.
type stillScreen struct{ remotedesktop.Backend }

func (stillScreen) Supported() (bool, string) { return true, "" }
func (stillScreen) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: 1, Width: 40, Height: 20, Scale: 1, Primary: true}}
}
func (stillScreen) Capture(protocol.RemoteDisplay) (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, 40, 20)), nil
}
func (stillScreen) Cursor() (int, int) { return 0, 0 }
func (stillScreen) Permissions() (string, string) {
	return protocol.RemoteDesktopPermGranted, protocol.RemoteDesktopPermGranted
}

func TestScreenStaysOnWhileItIsWatched(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: stillScreen{}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// Keep awake is off: it is about sleep, and someone who watches wants to see the screen anyway.
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.RemoteDesktop, c.KeepAwake = true, protocol.KeepAwakeOff
	}); err != nil {
		t.Fatal(err)
	}
	watched := func(want int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); d.screenOn.Leases() != want; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%d leases keep the display on, want %d", d.screenOn.Leases(), want)
			}
		}
	}
	watched(0)
	phones := make([]*client.Client, 2)
	for i := range phones {
		phones[i] = client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
		if err := phones[i].Connect(ctx); err != nil {
			t.Fatal(err)
		}
		defer phones[i].Close()
		if _, err := phones[i].StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{MaxWidth: 40}); err != nil {
			t.Fatal(err)
		}
	}
	watched(1)
	phones[0].Close()
	for deadline := time.Now().Add(10 * time.Second); len(d.remoteDesktop.Sessions()) != 1; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the closed client still watches")
		}
	}
	watched(1)
	phones[1].Close()
	watched(0)
}
