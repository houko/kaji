//go:build darwin && !ios

package remotedesktop

import (
	"image"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/go-vgo/robotgo/darwin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRoomOnADisplay(t *testing.T) {
	displays := (&macBackend{}).Displays()
	if !loadAX() || len(displays) == 0 {
		t.Skip("no display")
	}
	d := displays[0]
	room, all := roomOn(d), image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height)
	if room.Empty() || !room.In(all) {
		t.Fatalf("room %v on %v", room, all)
	}
	// A display AppKit does not know is free all over.
	other := protocol.RemoteDisplay{X: 90000, Y: 90000, Width: 100, Height: 100}
	if got := roomOn(other); got != image.Rect(90000, 90000, 90100, 90100) {
		t.Fatalf("room %v on an unknown display", got)
	}
}

// TestFitARealWindow moves a window of TextEdit, so it runs only where KAJI_FIT_WINDOW_TEST allows that, as on a CI machine.
func TestFitARealWindow(t *testing.T) {
	if os.Getenv("KAJI_FIT_WINDOW_TEST") == "" {
		t.Skip("KAJI_FIT_WINDOW_TEST is not set")
	}
	if !darwin.CheckAccess(false) {
		t.Fatal("this process has no Accessibility grant")
	}
	b := &macBackend{}
	d := b.Displays()[0]
	open := func(args ...string) {
		if out, err := exec.Command("/usr/bin/open", args...).CombinedOutput(); err != nil {
			t.Fatalf("open %v: %v %s", args, err, out)
		}
	}
	file := t.TempDir() + "/fit.txt"
	if err := os.WriteFile(file, []byte("fit"), 0o600); err != nil {
		t.Fatal(err)
	}
	open("-a", "TextEdit", file)
	t.Cleanup(func() { _ = exec.Command("/usr/bin/killall", "TextEdit", "Finder").Run() })
	front := func(app string) image.Rectangle {
		t.Helper()
		loadAX()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if name, _, _ := darwin.GetActiveApp(); name != app {
				continue
			}
			if w := frontWindow(); w != 0 {
				r, ok := w.bounds()
				w.release()
				if ok {
					return r
				}
			}
		}
		name, id, pid := darwin.GetActiveApp()
		t.Fatalf("no window of %s in front, but %s %s %d", app, name, id, pid)
		return image.Rectangle{}
	}
	before := front("TextEdit")
	f, err := b.FitWindow(d, 390, 780)
	if err != nil {
		t.Fatal(err)
	}
	fitted, ok := f.Bounds()
	want := fitSize(390, 780, roomOn(d).Size())
	t.Logf("window %v fitted to %v, asked for %v in %v", before, fitted, want, roomOn(d))
	if !ok || max(want.X-fitted.Dx(), fitted.Dx()-want.X, want.Y-fitted.Dy(), fitted.Dy()-want.Y) > 8 || !fitted.In(roomOn(d)) {
		t.Fatalf("fitted to %v, want %v", fitted, want)
	}

	// Another app comes to the front: its window is fitted, and this one goes back.
	open(t.TempDir())
	folder := front("Finder")
	next, ok := f.Bounds()
	t.Logf("window %v of Finder fitted to %v", folder, next)
	if !ok || !next.In(roomOn(d)) || next.Dy() <= next.Dx() {
		t.Fatalf("the window that came to the front is at %v", next)
	}
	open("-a", "TextEdit")
	if got := front("TextEdit"); got != before {
		t.Fatalf("the window behind went back to %v, not %v", got, before)
	}
	if again, ok := f.Bounds(); !ok || again != fitted {
		t.Fatalf("back in front it is at %v, not %v", again, fitted)
	}
	f.Restore()
	if got := front("TextEdit"); got != before {
		t.Fatalf("it went back to %v, not %v", got, before)
	}
}
