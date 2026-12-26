//go:build !js

package devices

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mvdan.cc/sh/v3/syntax"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	adbTimeout = 15 * time.Second
	// longPress is how long a right click holds a finger down.
	longPress = 700 * time.Millisecond
	// A finger that moved less than one part in tapSlop of the screen and lifted within tapTime tapped.
	tapSlop = 100
	tapTime = 350 * time.Millisecond
	// A drag without a duration of its own, as a session's three inputs at once, takes dragTime: Android takes a faster one for a fling.
	dragTime    = 400 * time.Millisecond
	minDragTime = 40 * time.Millisecond
	maxDragTime = 3 * time.Second
	// A wheel line moves the content by one part in scrollLines of the screen.
	scrollLines = 24
	scrollTime  = 150 * time.Millisecond
)

// adb runs Android's debug bridge, which reaches emulators and devices with USB or wireless debugging alike.
type adb struct {
	path func() string
	run  func(ctx context.Context, path string, args ...string) ([]byte, error)

	mu sync.Mutex
	// known keeps a device's state, by serial number, while it stays attached.
	known map[string]*android
}

func newADB() *adb { return &adb{path: findADB, run: runADB, known: map[string]*android{}} }

// findADB looks on the PATH and then where Android Studio puts the SDK; the PATH of a daemon started from the desktop often lacks it.
func findADB() string {
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	name := "adb"
	if runtime.GOOS == "windows" {
		name = "adb.exe"
	}
	home, _ := os.UserHomeDir()
	for _, sdk := range []string{os.Getenv("ANDROID_HOME"), os.Getenv("ANDROID_SDK_ROOT"), filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Android", "Sdk")} {
		if !filepath.IsAbs(sdk) {
			continue
		}
		p := filepath.Join(sdk, "platform-tools", name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func runADB(ctx context.Context, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	hideWindow(cmd)
	// The first call starts adb's server, which keeps the pipes of its parent open.
	cmd.WaitDelay = time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err != nil {
		if msg := strings.TrimSpace(errOut.String()); msg != "" {
			return nil, fmt.Errorf("adb: %s", msg)
		}
		return nil, fmt.Errorf("adb: %w", err)
	}
	return out.Bytes(), nil
}

func (a *adb) devices() []device {
	path := a.path()
	if path == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), adbTimeout)
	defer cancel()
	out, err := a.run(ctx, path, "devices", "-l")
	if err != nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	known := map[string]*android{}
	var list []device
	for _, at := range parseDevices(string(out)) {
		d := a.known[at.serial]
		if d == nil {
			d = &android{adb: a, path: path, serial: at.serial}
			if d.w, d.h, err = d.screenSize(ctx); err != nil {
				continue
			}
		}
		d.model = at.model
		known[at.serial] = d
		list = append(list, d)
	}
	a.known = known
	return list
}

type attachedDevice struct{ serial, model string }

// parseDevices reads `adb devices -l`. A device that is offline or has not allowed this computer yet cannot be shown.
func parseDevices(out string) []attachedDevice {
	var list []attachedDevice
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 2 || f[1] != "device" {
			continue
		}
		at := attachedDevice{serial: f[0], model: f[0]}
		for _, kv := range f[2:] {
			if m, ok := strings.CutPrefix(kv, "model:"); ok && m != "" {
				at.model = strings.ReplaceAll(m, "_", " ")
			}
		}
		list = append(list, at)
	}
	// Two of one model are told apart by their serial numbers.
	counts := map[string]int{}
	for _, at := range list {
		counts[at.model]++
	}
	for i, at := range list {
		if counts[at.model] > 1 {
			list[i].model = at.model + " (" + at.serial + ")"
		}
	}
	return list
}

// android is one device adb reaches.
type android struct {
	adb     *adb
	path    string
	serial  string
	model   string
	sizeMu  sync.Mutex
	w, h    int
	inputMu sync.Mutex
	down    *protocol.RemoteDesktopInput
	downAt  time.Time
}

func (d *android) key() string  { return "adb:" + d.serial }
func (d *android) name() string { return d.model }

func (d *android) size() (int, int) {
	d.sizeMu.Lock()
	defer d.sizeMu.Unlock()
	return d.w, d.h
}

func (d *android) command(ctx context.Context, args ...string) ([]byte, error) {
	return d.adb.run(ctx, d.path, append([]string{"-s", d.serial}, args...)...)
}

func (d *android) shell(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), adbTimeout)
	defer cancel()
	_, err := d.command(ctx, append([]string{"shell"}, args...)...)
	return err
}

var wmSize = regexp.MustCompile(`size: (\d+)x(\d+)`)

// screenSize asks for the size; an override follows the physical size and is the one in use.
func (d *android) screenSize(ctx context.Context) (int, int, error) {
	out, err := d.command(ctx, "shell", "wm", "size")
	if err != nil {
		return 0, 0, err
	}
	all := wmSize.FindAllSubmatch(out, -1)
	if len(all) == 0 {
		return 0, 0, fmt.Errorf("no screen size in %q", clip(out))
	}
	last := all[len(all)-1]
	w, _ := strconv.Atoi(string(last[1]))
	h, _ := strconv.Atoi(string(last[2]))
	return w, h, nil
}

func clip(b []byte) string {
	const most = 200
	if len(b) > most {
		b = b[:most]
	}
	return strings.TrimSpace(string(b))
}

func (d *android) Capture() (*image.RGBA, error) {
	ctx, cancel := context.WithTimeout(context.Background(), adbTimeout)
	defer cancel()
	out, err := d.command(ctx, "exec-out", "screencap")
	if err != nil {
		return nil, err
	}
	img, err := parseScreencap(out)
	if err != nil {
		return nil, err
	}
	d.sizeMu.Lock()
	d.w, d.h = img.Bounds().Dx(), img.Bounds().Dy()
	d.sizeMu.Unlock()
	return img, nil
}

// Pixel formats of screencap that are four bytes in RGBA order.
const (
	pixelRGBA = 1
	pixelRGBX = 2
)

// parseScreencap reads screencap's raw output, which needs no picture codec on either side: width, height and format, since Android 9 the colour space too, and the pixels.
func parseScreencap(out []byte) (*image.RGBA, error) {
	if len(out) < 12 {
		return nil, fmt.Errorf("the device sent no picture: %s", clip(out))
	}
	w, h, format := int(binary.LittleEndian.Uint32(out)), int(binary.LittleEndian.Uint32(out[4:])), binary.LittleEndian.Uint32(out[8:])
	const mostPixels = 64 << 20
	if w <= 0 || h <= 0 || w > mostPixels/h {
		return nil, fmt.Errorf("the device sent no picture: %s", clip(out))
	}
	if format != pixelRGBA && format != pixelRGBX {
		return nil, fmt.Errorf("the device sent a picture in the unknown format %d", format)
	}
	head := len(out) - w*h*4
	if head != 12 && head != 16 {
		return nil, fmt.Errorf("the device sent %d bytes for a %dx%d picture", len(out), w, h)
	}
	return &image.RGBA{Pix: out[head:], Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, nil
}

// Input applies in with Android's input command. That command takes a whole gesture, so a drag is sent when the finger lifts, with the time it took.
func (d *android) Input(in protocol.RemoteDesktopInput) error {
	d.inputMu.Lock()
	defer d.inputMu.Unlock()
	switch in.Kind {
	case protocol.RemoteInputMove:
		return nil
	case protocol.RemoteInputDown:
		d.down, d.downAt = &in, time.Now()
		return nil
	case protocol.RemoteInputUp:
		from := d.down
		d.down = nil
		if from == nil {
			return nil
		}
		return d.lift(*from, in, time.Since(d.downAt))
	case protocol.RemoteInputClick:
		for range max(in.Clicks, 1) {
			if err := d.tap(in, in.Button); err != nil {
				return err
			}
		}
		return nil
	case protocol.RemoteInputScroll:
		return d.scroll(in)
	case protocol.RemoteInputKey:
		if in.Up && !in.Down {
			return nil
		}
		return d.pressKey(in.Key, in.Modifiers)
	case protocol.RemoteInputText:
		return d.typeText(in.Text)
	}
	return fmt.Errorf("unknown remote desktop input %q", in.Kind)
}

// point is where in is on the screen, in pixels.
func (d *android) point(in protocol.RemoteDesktopInput) (int, int) {
	w, h := d.size()
	at := func(v float64, n int) int { return int(min(max(v, 0), 1)*float64(max(n-1, 0)) + 0.5) }
	return at(in.X, w), at(in.Y, h)
}

func (d *android) lift(from, to protocol.RemoteDesktopInput, took time.Duration) error {
	w, h := d.size()
	x1, y1 := d.point(from)
	x2, y2 := d.point(to)
	if math.Hypot(float64(x2-x1), float64(y2-y1)) < float64(max(w, h))/tapSlop {
		if took < tapTime {
			return d.tap(from, from.Button)
		}
		return d.swipe(x1, y1, x1, y1, min(took, maxDragTime))
	}
	if took < minDragTime {
		took = dragTime
	}
	return d.swipe(x1, y1, x2, y2, min(took, maxDragTime))
}

// tap taps, holds the finger down for a right click, and goes to the home screen for a middle click.
func (d *android) tap(in protocol.RemoteDesktopInput, button string) error {
	x, y := d.point(in)
	switch button {
	case protocol.RemoteButtonRight:
		return d.swipe(x, y, x, y, longPress)
	case protocol.RemoteButtonMiddle:
		return d.pressKey(protocol.RemoteKeyHome, nil)
	}
	return d.shell("input", "tap", strconv.Itoa(x), strconv.Itoa(y))
}

func (d *android) swipe(x1, y1, x2, y2 int, took time.Duration) error {
	return d.shell("input", "swipe", strconv.Itoa(x1), strconv.Itoa(y1), strconv.Itoa(x2), strconv.Itoa(y2), strconv.FormatInt(took.Milliseconds(), 10))
}

// scroll drags the content by in's wheel lines, starting at the pointer and staying on the screen.
func (d *android) scroll(in protocol.RemoteDesktopInput) error {
	if in.DX == 0 && in.DY == 0 {
		return nil
	}
	w, h := d.size()
	x, y := d.point(in)
	// The edges of the screen are for the system's own gestures.
	end := func(from, lines, n int) int {
		return min(max(from-lines*n/scrollLines, n/20), n-1-n/20)
	}
	x2, y2 := x, y
	if in.DX != 0 {
		x2 = end(x, in.DX, w)
	}
	if in.DY != 0 {
		y2 = end(y, in.DY, h)
	}
	return d.swipe(x, y, x2, y2, scrollTime)
}

// keyCodes name the keys as Android does. Escape goes back and home opens the home screen, for which a keyboard has no keys of its own.
var keyCodes = map[string]string{
	protocol.RemoteKeyEnter:     "ENTER",
	protocol.RemoteKeyEscape:    "BACK",
	protocol.RemoteKeyTab:       "TAB",
	protocol.RemoteKeyBackspace: "DEL",
	protocol.RemoteKeyDelete:    "FORWARD_DEL",
	protocol.RemoteKeySpace:     "SPACE",
	protocol.RemoteKeyUp:        "DPAD_UP",
	protocol.RemoteKeyDown:      "DPAD_DOWN",
	protocol.RemoteKeyLeft:      "DPAD_LEFT",
	protocol.RemoteKeyRight:     "DPAD_RIGHT",
	protocol.RemoteKeyHome:      "HOME",
	protocol.RemoteKeyEnd:       "MOVE_END",
	protocol.RemoteKeyPageUp:    "PAGE_UP",
	protocol.RemoteKeyPageDown:  "PAGE_DOWN",
}

var modifierCodes = map[string]string{
	protocol.RemoteModShift: "SHIFT_LEFT",
	protocol.RemoteModCtrl:  "CTRL_LEFT",
	protocol.RemoteModAlt:   "ALT_LEFT",
	// Apps on Android take ctrl for what cmd does on a Mac.
	protocol.RemoteModMeta: "CTRL_LEFT",
}

func (d *android) pressKey(key string, modifiers []string) error {
	code, named := keyCodes[key]
	if !named {
		if len(key) != 1 || !isKeyChar(key[0]) {
			if len(modifiers) > 0 {
				return fmt.Errorf("an Android device has no key %q", key)
			}
			return d.typeText(key)
		}
		if len(modifiers) == 0 {
			return d.typeText(key)
		}
		code = strings.ToUpper(key)
	}
	var held []string
	for _, m := range modifiers {
		if c := modifierCodes[m]; c != "" && !slices.Contains(held, "KEYCODE_"+c) {
			held = append(held, "KEYCODE_"+c)
		}
	}
	if len(held) > 0 {
		return d.shell(append(append([]string{"input", "keycombination"}, held...), "KEYCODE_"+code)...)
	}
	return d.shell("input", "keyevent", "KEYCODE_"+code)
}

func isKeyChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// typeText types text, line by line. Android's input command only knows the characters of a US keyboard and fails on others halfway through, so they are refused up front.
func (d *android) typeText(text string) error {
	for _, r := range text {
		if r != '\n' && (r < ' ' || r > '~') {
			return fmt.Errorf("adb cannot type %q: it only types plain ASCII text", r)
		}
	}
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			if err := d.pressKey(protocol.RemoteKeyEnter, nil); err != nil {
				return err
			}
		}
		for _, part := range textParts(line) {
			quoted, err := syntax.Quote(part, syntax.LangMirBSDKorn)
			if err != nil {
				return err
			}
			if err := d.shell("input", "text", quoted); err != nil {
				return err
			}
		}
	}
	return nil
}

// textParts splits line where it has "%s", which the input command types as a space, and writes its spaces that way.
func textParts(line string) []string {
	var parts []string
	for line != "" {
		part := line
		if i := strings.Index(line, "%s"); i >= 0 {
			part = line[:i+1]
		}
		line = line[len(part):]
		parts = append(parts, strings.ReplaceAll(part, " ", "%s"))
	}
	return parts
}
