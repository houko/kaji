//go:build !js

package devices

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/devices/iossim"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const simListing = `{"devices":{
"com.apple.CoreSimulator.SimRuntime.watchOS-27-0":[{"udid":"W","name":"Watch","state":"Booted","deviceTypeIdentifier":"watch"}],
"com.apple.CoreSimulator.SimRuntime.iOS-27-0":[
{"udid":"U2","name":"Tablet","state":"Booted","deviceTypeIdentifier":"unknown"},
{"udid":"U1","name":"Phone","state":"Booted","deviceTypeIdentifier":"phone"},
{"udid":"U3","name":"Off","state":"Shutdown","deviceTypeIdentifier":"phone"}]}}`

// fakeXcode answers simctl and plutil, and its simulators' processes record what they are told.
type fakeXcode struct {
	mu     sync.Mutex
	ops    []string
	pasted string
	starts int
	// dies ends the process at its next operation.
	dies bool
}

func (f *fakeXcode) run(_ context.Context, stdin, name string, args ...string) ([]byte, error) {
	switch line := strings.Join(args, " "); {
	case strings.HasSuffix(line, "devices booted"):
		return []byte(simListing), nil
	case strings.HasSuffix(line, "devicetypes"):
		return []byte(`{"devicetypes":[{"identifier":"phone","bundlePath":"/types/phone"}]}`), nil
	case strings.HasSuffix(line, "/types/phone/Contents/Resources/capabilities.plist"):
		return []byte(`{"capabilities":{"ScreenDimensionsCapability":{"main-screen-width":1206,"main-screen-height":2622}}}`), nil
	case line == "pbcopy U1":
		f.pasted = stdin
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected %s %v", name, args)
}

func (f *fakeXcode) start(string, string) (*simProcess, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		defer outW.Close()
		lines := bufio.NewScanner(inR)
		for lines.Scan() {
			var op iossim.Op
			_ = json.Unmarshal(lines.Bytes(), &op)
			f.mu.Lock()
			dies := f.dies
			f.dies = false
			if op.Op != iossim.OpCapture {
				f.ops = append(f.ops, describeOp(op))
			}
			f.mu.Unlock()
			if dies {
				return
			}
			if op.Op == iossim.OpCapture {
				_, _ = outW.Write(append([]byte{2, 0, 0, 0, 16, 0, 0, 0, 2, 0, 0, 0, 1}, make([]byte, 8)...))
				continue
			}
			_, _ = outW.Write([]byte{0, 0, 0, 0, 0})
		}
	}()
	return &simProcess{in: inW, out: bufio.NewReader(outR), stop: func() { _ = inW.Close(); _ = inR.Close() }, reason: func() string { return "SimulatorKit crashed" }}, nil
}

func describeOp(op iossim.Op) string {
	way := "down"
	if op.Up {
		way = "up"
	}
	switch op.Op {
	case iossim.OpTouch:
		return fmt.Sprintf("%s %.2f,%.2f", way, op.X, op.Y)
	case iossim.OpKey:
		return fmt.Sprintf("%s %#x", way, op.Usage)
	case iossim.OpRotate:
		return fmt.Sprintf("turn %d", op.Orientation)
	}
	return op.Op
}

func (f *fakeXcode) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.ops
	f.ops = nil
	return out
}

func attachSims(f *fakeXcode) *Attached {
	c := newSimctl("kaji")
	c.developer, c.run, c.start = func() string { return "/Xcode" }, f.run, f.start
	return newAttached(c.devices)
}

func TestSimulators(t *testing.T) {
	f := &fakeXcode{}
	at := attachSims(f)
	got := at.Displays()
	if len(got) != 2 || got[0].Name != "Phone" || got[0].Width != 1206 || got[0].Height != 2622 || got[1].Name != "Tablet" {
		t.Fatalf("displays = %+v", got)
	}
	if f.starts != 0 {
		t.Fatal("listing started a process")
	}
	screen := at.Screen(got[0].ID)
	if img, err := screen.Capture(); err != nil || img.Bounds().Dx() != 2 {
		t.Fatalf("capture = %v", err)
	}
	// A process that crashed says why, and the next call has a new one.
	f.mu.Lock()
	f.dies = true
	f.mu.Unlock()
	if _, err := screen.Capture(); err == nil || err.Error() != "SimulatorKit crashed" {
		t.Fatalf("capture after a crash = %v", err)
	}
	if _, err := screen.Capture(); err != nil || f.starts != 2 {
		t.Fatalf("capture with a new process = %v, %d starts", err, f.starts)
	}
	c := newSimctl("kaji")
	c.developer = func() string { return "" }
	c.run = func(context.Context, string, string, ...string) ([]byte, error) { return nil, errors.New("ran") }
	if list := c.devices(); len(list) != 0 {
		t.Fatalf("simulators without Xcode: %v", list)
	}
}

func TestSimulatorInput(t *testing.T) {
	f := &fakeXcode{}
	at := attachSims(f)
	screen := at.Screen(at.Displays()[0].ID)
	key := func(k string, mods ...string) protocol.RemoteDesktopInput {
		return protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: k, Modifiers: mods}
	}
	click := protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 0.5, Y: 0.25}
	home := click
	home.Button = protocol.RemoteButtonMiddle
	for _, c := range []struct {
		name string
		in   []protocol.RemoteDesktopInput
		want []string
	}{
		{"tap", []protocol.RemoteDesktopInput{click}, []string{"down 0.50,0.25", "up 0.50,0.25"}},
		{"middle click", []protocol.RemoteDesktopInput{home}, []string{"home"}},
		{"small drag", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputDown, X: 0.5, Y: 0.5}, {Kind: protocol.RemoteInputMove, X: 0.5, Y: 0.55}, {Kind: protocol.RemoteInputUp, X: 0.5, Y: 0.6}}, []string{"down 0.50,0.50", "down 0.50,0.55", "down 0.50,0.60", "up 0.50,0.60"}},
		{"a pointer that only passes", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputMove, X: 0.1}, {Kind: protocol.RemoteInputUp}}, nil},
		{"shortcut", []protocol.RemoteDesktopInput{key("c", protocol.RemoteModMeta)}, []string{"down 0xe3", "down 0x6", "up 0x6", "up 0xe3"}},
		{"home key", []protocol.RemoteDesktopInput{key(protocol.RemoteKeyHome)}, []string{"home"}},
		{"turning around", []protocol.RemoteDesktopInput{key("left", protocol.RemoteModMeta), key("left", protocol.RemoteModMeta), key("right", protocol.RemoteModMeta), key("right", protocol.RemoteModMeta), key("right", protocol.RemoteModMeta)}, []string{"turn 3", "turn 2", "turn 3", "turn 1", "turn 4"}},
		{"text", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputText, Text: "a?\n0"}}, []string{"down 0x4", "up 0x4", "down 0xe1", "down 0x38", "up 0x38", "up 0xe1", "down 0x28", "up 0x28", "down 0x27", "up 0x27"}},
		{"pasted text", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputText, Text: "日本"}}, []string{"down 0xe3", "down 0x19", "up 0x19", "up 0xe3"}},
	} {
		for _, in := range c.in {
			if err := screen.Input(in); err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		}
		if got := f.took(); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if f.pasted != "日本" {
		t.Errorf("the clipboard has %q", f.pasted)
	}
	// A session drags in one jump, which has to arrive as a movement.
	for _, in := range []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputDown, X: 0.5, Y: 0.9}, {Kind: protocol.RemoteInputMove, X: 0.5, Y: 0.1}, {Kind: protocol.RemoteInputUp, X: 0.5, Y: 0.1}} {
		if err := screen.Input(in); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.took(); len(got) < 15 || got[0] != "down 0.50,0.90" || got[len(got)-2] != "down 0.50,0.10" || got[len(got)-1] != "up 0.50,0.10" {
		t.Errorf("a long drag: %q", got)
	}
	if err := screen.Input(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputScroll, X: 0.5, Y: 0.5, DY: 100}); err != nil {
		t.Fatal(err)
	}
	if got := f.took(); got[0] != "down 0.50,0.50" || got[len(got)-1] != "up 0.50,0.08" {
		t.Errorf("a scroll: %q", got)
	}
}

func TestUSKeyboard(t *testing.T) {
	for r, want := range map[rune]string{'a': "0x4 false", 'Z': "0x1d true", '1': "0x1e false", ')': "0x27 true", '-': "0x2d false", '\\': "0x31 false", ';': "0x33 false", '"': "0x34 true", '~': "0x35 true", '/': "0x38 false"} {
		usage, shift, ok := charKey(r)
		if got := fmt.Sprintf("%#x %v", usage, shift); !ok || got != want {
			t.Errorf("%q is %s, want %s", r, got, want)
		}
	}
	for r := rune(' '); r <= '~'; r++ {
		if _, _, ok := charKey(r); !ok {
			t.Errorf("no key for %q", r)
		}
	}
	if _, _, ok := charKey('é'); ok {
		t.Error("a US keyboard has no é")
	}
}
