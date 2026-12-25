//go:build !js

package devices

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeADB answers for a 1080x2400 phone and an emulator that is still offline, and records what else it is told.
type fakeADB struct {
	mu      sync.Mutex
	listing string
	w, h    int
	calls   []string
}

const phoneListing = "* daemon started successfully\nList of devices attached\n8AXY  device usb:1-1 product:crosshatch model:Pixel_3_XL device:crosshatch transport_id:1\nemulator-5554 offline transport_id:2\nR5 unauthorized transport_id:3\n\n"

func (f *fakeADB) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(args, " ")
	switch {
	case line == "devices -l":
		return []byte(f.listing), nil
	case strings.HasSuffix(line, "wm size"):
		return []byte("Physical size: 1440x3200\nOverride size: 1080x2400\n"), nil
	case strings.HasSuffix(line, "screencap"):
		return screencap(f.w, f.h, 16), nil
	}
	f.calls = append(f.calls, strings.TrimPrefix(line, "-s 8AXY shell input "))
	return nil, nil
}

func (f *fakeADB) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

func screencap(w, h, head int) []byte {
	out := make([]byte, head+w*h*4)
	binary.LittleEndian.PutUint32(out, uint32(w))
	binary.LittleEndian.PutUint32(out[4:], uint32(h))
	binary.LittleEndian.PutUint32(out[8:], pixelRGBA)
	for i := head; i < len(out); i++ {
		out[i] = byte(i - head)
	}
	return out
}

func attach(f *fakeADB) *Attached {
	a := newADB()
	a.path, a.run = func() string { return "adb" }, f.run
	return newAttached(a.devices)
}

func TestAndroidList(t *testing.T) {
	f := &fakeADB{listing: phoneListing, w: 1080, h: 2400}
	at := attach(f)
	want := protocol.RemoteDisplay{ID: protocol.FirstDeviceDisplayID, Width: 1080, Height: 2400, Scale: 1, Name: "Pixel 3 XL"}
	if got := at.Displays(); len(got) != 1 || got[0] != want {
		t.Fatalf("displays = %+v", got)
	}
	// The size follows the turned screen, and an ID stays with its device.
	f.w, f.h = 2400, 1080
	img, err := at.Screen(want.ID).Capture()
	if err != nil || img.Bounds().Dx() != 2400 || img.Pix[5] != 5 {
		t.Fatalf("capture: %v", err)
	}
	f.listing = "List of devices attached\nemulator-5554 device model:sdk_gphone64 transport_id:4\n8AXY device model:Pixel_3_XL transport_id:5\n"
	at.listed = time.Time{}
	if got := at.Displays(); len(got) != 2 || got[0].ID != want.ID+1 || got[0].Name != "sdk gphone64" || got[1].ID != want.ID || got[1].Width != 2400 {
		t.Fatalf("displays = %+v", got)
	}
	f.listing = "List of devices attached\n"
	at.listed = time.Time{}
	if got := at.Displays(); len(got) != 0 || at.Screen(want.ID) != nil {
		t.Fatalf("a detached device is still there: %+v", got)
	}
	twins := parseDevices("A device model:Pixel_9\nB device model:Pixel_9\nC device\n")
	if len(twins) != 3 || twins[0].model != "Pixel 9 (A)" || twins[1].model != "Pixel 9 (B)" || twins[2].model != "C" {
		t.Fatalf("devices of one model = %+v", twins)
	}
}

func TestNoADB(t *testing.T) {
	a := newADB()
	a.path = func() string { return "" }
	a.run = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("ran") }
	if got := newAttached(a.devices).Displays(); len(got) != 0 {
		t.Fatalf("displays = %+v", got)
	}
}

func TestParseScreencap(t *testing.T) {
	for _, head := range []int{12, 16} {
		if img, err := parseScreencap(screencap(3, 2, head)); err != nil || img.Pix[0] != 0 || img.Pix[23] != 23 {
			t.Errorf("a header of %d bytes: %v", head, err)
		}
	}
	short := screencap(3, 2, 16)
	other := screencap(3, 2, 16)
	other[8] = 4
	huge := screencap(1, 1, 16)
	binary.LittleEndian.PutUint32(huge, 1<<31)
	for name, out := range map[string][]byte{"nothing": nil, "an error": []byte("error: secure window"), "a cut picture": short[:20], "another format": other, "a huge one": huge} {
		if _, err := parseScreencap(out); err == nil {
			t.Errorf("took %s for a picture", name)
		}
	}
}

func TestAndroidInput(t *testing.T) {
	f := &fakeADB{listing: phoneListing, w: 1080, h: 2400}
	at := attach(f)
	screen := at.Screen(at.Displays()[0].ID).(*android)
	in := func(kind string, x, y float64, more ...func(*protocol.RemoteDesktopInput)) protocol.RemoteDesktopInput {
		i := protocol.RemoteDesktopInput{Kind: kind, X: x, Y: y}
		for _, m := range more {
			m(&i)
		}
		return i
	}
	button := func(b string) func(*protocol.RemoteDesktopInput) {
		return func(i *protocol.RemoteDesktopInput) { i.Button = b }
	}
	key := func(k string, mods ...string) protocol.RemoteDesktopInput {
		return protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: k, Modifiers: mods}
	}
	up := key("a")
	up.Up = true
	for _, c := range []struct {
		name string
		in   []protocol.RemoteDesktopInput
		want []string
	}{
		{"tap", []protocol.RemoteDesktopInput{in(protocol.RemoteInputClick, 0.5, 0.5)}, []string{"tap 540 1200"}},
		{"double tap", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputClick, X: 1, Y: 1, Clicks: 2}}, []string{"tap 1079 2399", "tap 1079 2399"}},
		{"right click holds", []protocol.RemoteDesktopInput{in(protocol.RemoteInputClick, 0, 0, button(protocol.RemoteButtonRight))}, []string{"swipe 0 0 0 0 700"}},
		{"down and up taps", []protocol.RemoteDesktopInput{in(protocol.RemoteInputDown, 0.5, 0.5), in(protocol.RemoteInputMove, 0.501, 0.5), in(protocol.RemoteInputUp, 0.501, 0.5)}, []string{"tap 540 1200"}},
		{"drag", []protocol.RemoteDesktopInput{in(protocol.RemoteInputDown, 0.5, 0.75), in(protocol.RemoteInputMove, 0.5, 0.5), in(protocol.RemoteInputUp, 0.5, 0.25)}, []string{"swipe 540 1799 540 600 400"}},
		{"an up alone", []protocol.RemoteDesktopInput{in(protocol.RemoteInputUp, 0.5, 0.5)}, nil},
		{"scroll down", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputScroll, X: 0.5, Y: 0.5, DY: 3}}, []string{"swipe 540 1200 540 900 150"}},
		{"scroll far", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputScroll, X: 0.5, Y: 0.5, DY: 300}}, []string{"swipe 540 1200 540 120 150"}},
		{"keys", []protocol.RemoteDesktopInput{key(protocol.RemoteKeyEscape), key(protocol.RemoteKeyHome), key("a"), up}, []string{"keyevent KEYCODE_BACK", "keyevent KEYCODE_HOME", "text a"}},
		{"shortcut", []protocol.RemoteDesktopInput{key("c", protocol.RemoteModMeta, protocol.RemoteModCtrl)}, []string{"keycombination KEYCODE_CTRL_LEFT KEYCODE_C"}},
		{"text", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputText, Text: "it's 5%s; rm -rf $HOME\nok"}}, []string{`text "it's%s5%"`, "text 's;%srm%s-rf%s$HOME'", "keyevent KEYCODE_ENTER", "text ok"}},
	} {
		for _, i := range c.in {
			if err := screen.Input(i); err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		}
		if got := f.took(); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	for _, bad := range []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputText, Text: "日本"}, key("é"), key("é", protocol.RemoteModCtrl), {Kind: "pinch"}} {
		if err := screen.Input(bad); err == nil {
			t.Errorf("took %+v", bad)
		}
	}
	if got := f.took(); len(got) != 0 {
		t.Errorf("sent %q for inputs it refused", got)
	}
}
