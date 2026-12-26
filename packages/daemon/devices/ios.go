//go:build !js

package devices

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devices/iossim"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	simctlTimeout = 15 * time.Second
	// workerIdle ends the process that operates a simulator nobody looks at.
	workerIdle = time.Minute
	// workerHangs ends one that does not answer.
	workerHangs = 15 * time.Second
	// iOS takes a finger that is lifted sooner than touchTime for no tap at all.
	touchTime = 50 * time.Millisecond
	tapPause  = 80 * time.Millisecond
	// A finger that jumps by more than glideJump of the screen glides there, a step every glideStep, or iOS sees no drag.
	glideJump = 0.08
	glideStep = 16 * time.Millisecond
	// restTime holds the finger still before a scroll ends, so the content stays where it was dragged.
	restTime = 60 * time.Millisecond
)

// simctl finds the booted simulators of the Xcode on this Mac.
type simctl struct {
	developer func() string
	run       func(ctx context.Context, stdin string, name string, args ...string) ([]byte, error)
	// start starts the process that operates simulator udid.
	start func(developer, udid string) (*simProcess, error)

	mu    sync.Mutex
	known map[string]*iosSim
	// sizes are the screens of device types, by the path of their bundle.
	sizes map[string]image.Point
}

// newSimctl uses kaji, the command line program, for the processes that operate a simulator.
func newSimctl(kaji string) *simctl {
	return &simctl{developer: findDeveloper, run: runTool, known: map[string]*iosSim{}, sizes: map[string]image.Point{},
		start: func(developer, udid string) (*simProcess, error) { return startSimProcess(kaji, developer, udid) }}
}

// findDeveloper is the developer directory of the first Xcode with simulators: the one chosen in the environment or with xcode-select, or the usual place. The Command Line Tools have none, and asking them for simctl would open an installer.
func findDeveloper() string {
	dirs := []string{os.Getenv("DEVELOPER_DIR")}
	ctx, cancel := context.WithTimeout(context.Background(), simctlTimeout)
	defer cancel()
	if out, err := runTool(ctx, "", "/usr/bin/xcode-select", "-p"); err == nil {
		dirs = append(dirs, strings.TrimSpace(string(out)))
	}
	for _, dir := range append(dirs, "/Applications/Xcode.app/Contents/Developer") {
		if filepath.IsAbs(dir) {
			if _, err := os.Stat(filepath.Join(dir, "usr", "bin", "simctl")); err == nil {
				return dir
			}
		}
	}
	return ""
}

func runTool(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if msg := strings.TrimSpace(errOut.String()); err != nil && msg != "" {
		return nil, fmt.Errorf("%s: %s", filepath.Base(name), msg)
	}
	return out, err
}

func (c *simctl) devices() []device {
	developer := c.developer()
	if developer == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), simctlTimeout)
	defer cancel()
	tool := filepath.Join(developer, "usr", "bin", "simctl")
	out, err := c.run(ctx, "", tool, "list", "-j", "devices", "booted")
	if err != nil {
		return nil
	}
	booted, err := parseSimulators(out)
	if err != nil || len(booted) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	known := map[string]*iosSim{}
	var list []device
	for _, b := range booted {
		d := c.known[b.UDID]
		if d == nil {
			size := c.screenSize(ctx, tool, b.Type)
			d = &iosSim{ctl: c, developer: developer, udid: b.UDID, w: size.X, h: size.Y, orientation: iossim.Portrait}
		}
		d.title = b.Name
		known[b.UDID] = d
		list = append(list, d)
	}
	c.known = known
	return list
}

type bootedSim struct {
	UDID  string `json:"udid"`
	Name  string `json:"name"`
	State string `json:"state"`
	Type  string `json:"deviceTypeIdentifier"`
}

// parseSimulators reads `simctl list -j devices booted`, leaving out watches and TVs, which take other input.
func parseSimulators(out []byte) ([]bootedSim, error) {
	var listed struct {
		Devices map[string][]bootedSim `json:"devices"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, err
	}
	var sims []bootedSim
	for runtime, list := range listed.Devices {
		if !strings.Contains(runtime, ".iOS-") {
			continue
		}
		for _, d := range list {
			if d.State == "Booted" {
				sims = append(sims, d)
			}
		}
	}
	slices.SortFunc(sims, func(a, b bootedSim) int {
		return strings.Compare(a.Name+a.UDID, b.Name+b.UDID)
	})
	return sims, nil
}

// screenSize reads the upright screen of a device type from Xcode's description of it. Without one the size is known with the first picture.
func (c *simctl) screenSize(ctx context.Context, tool, deviceType string) image.Point {
	if size, ok := c.sizes[deviceType]; ok {
		return size
	}
	var size image.Point
	var listed struct {
		Types []struct{ BundlePath, Identifier string } `json:"devicetypes"`
	}
	if out, err := c.run(ctx, "", tool, "list", "-j", "devicetypes"); err == nil && json.Unmarshal(out, &listed) == nil {
		for _, t := range listed.Types {
			if t.Identifier != deviceType {
				continue
			}
			var known struct {
				Capabilities struct {
					Screen struct {
						Width  int `json:"main-screen-width"`
						Height int `json:"main-screen-height"`
					} `json:"ScreenDimensionsCapability"`
				} `json:"capabilities"`
			}
			path := filepath.Join(t.BundlePath, "Contents", "Resources", "capabilities.plist")
			if out, err := c.run(ctx, "", "/usr/bin/plutil", "-convert", "json", "-o", "-", path); err == nil && json.Unmarshal(out, &known) == nil {
				screen := known.Capabilities.Screen
				size = image.Pt(screen.Width, screen.Height)
			}
		}
	}
	c.sizes[deviceType] = size
	return size
}

// simProcess is a running `kaji _ios-simulator`.
type simProcess struct {
	in     io.Writer
	out    *bufio.Reader
	stop   func()
	reason func() string
}

func startSimProcess(kaji, developer, udid string) (*simProcess, error) {
	if kaji == "" {
		return nil, errors.New("simulators need the kaji command line program next to the daemon")
	}
	cmd := exec.Command(kaji, "_ios-simulator", developer, udid)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	wait := sync.OnceFunc(func() { _ = cmd.Wait() })
	return &simProcess{in: in, out: bufio.NewReaderSize(out, 1<<20),
		stop: func() {
			_ = in.Close()
			_ = cmd.Process.Kill()
			wait()
		},
		reason: func() string {
			wait()
			msg := strings.TrimSpace(errOut.String())
			return strings.TrimSpace(msg[strings.LastIndexByte(msg, '\n')+1:])
		},
	}, nil
}

// iosSim is one booted simulator.
type iosSim struct {
	ctl       *simctl
	developer string
	udid      string
	title     string

	sizeMu sync.Mutex
	w, h   int

	callMu sync.Mutex
	proc   *simProcess
	idle   *time.Timer

	inputMu     sync.Mutex
	down        bool
	downAt      time.Time
	x, y        float64
	orientation int
}

func (d *iosSim) key() string  { return "ios:" + d.udid }
func (d *iosSim) name() string { return d.title }

func (d *iosSim) size() (int, int) {
	d.sizeMu.Lock()
	defer d.sizeMu.Unlock()
	return d.w, d.h
}

// call has the simulator's process do op, starting it when there is none.
func (d *iosSim) call(op iossim.Op) (*image.RGBA, error) {
	d.callMu.Lock()
	defer d.callMu.Unlock()
	if d.proc == nil {
		p, err := d.ctl.start(d.developer, d.udid)
		if err != nil {
			return nil, err
		}
		d.proc = p
		d.idle = time.AfterFunc(workerIdle, func() {
			d.callMu.Lock()
			defer d.callMu.Unlock()
			if d.proc == p {
				d.end()
			}
		})
	}
	p := d.proc
	d.idle.Reset(workerIdle)
	hangs := time.AfterFunc(workerHangs, p.stop)
	pic, err := iossim.Call(p.in, p.out, op)
	hangs.Stop()
	var refused *iossim.Refusal
	if err != nil && !errors.As(err, &refused) {
		d.end()
		if reason := p.reason(); reason != "" {
			err = errors.New(reason)
		} else {
			err = fmt.Errorf("the simulator's screen stopped: %w", err)
		}
	}
	return pic, err
}

// end stops the process; the caller holds callMu.
func (d *iosSim) end() {
	d.idle.Stop()
	d.proc.stop()
	d.proc = nil
}

func (d *iosSim) Capture() (*image.RGBA, error) {
	img, err := d.call(iossim.Op{Op: iossim.OpCapture})
	if err != nil {
		return nil, err
	}
	if img == nil {
		return nil, errors.New("the simulator sent no picture")
	}
	d.sizeMu.Lock()
	d.w, d.h = img.Bounds().Dx(), img.Bounds().Dy()
	d.sizeMu.Unlock()
	return img, nil
}

func (d *iosSim) Input(in protocol.RemoteDesktopInput) error {
	d.inputMu.Lock()
	defer d.inputMu.Unlock()
	x, y := min(max(in.X, 0), 1), min(max(in.Y, 0), 1)
	switch in.Kind {
	case protocol.RemoteInputMove:
		if !d.down {
			return nil
		}
		return d.glide(x, y)
	case protocol.RemoteInputDown:
		return d.press(x, y)
	case protocol.RemoteInputUp:
		if !d.down {
			return nil
		}
		return errors.Join(d.glide(x, y), d.lift())
	case protocol.RemoteInputClick:
		if in.Button == protocol.RemoteButtonMiddle {
			return d.do(iossim.Op{Op: iossim.OpHome})
		}
		for i := range max(in.Clicks, 1) {
			if i > 0 {
				time.Sleep(tapPause)
			}
			if err := d.press(x, y); err != nil {
				return err
			}
			if in.Button == protocol.RemoteButtonRight {
				time.Sleep(longPress)
			}
			if err := d.lift(); err != nil {
				return err
			}
		}
		return nil
	case protocol.RemoteInputScroll:
		return d.scroll(x, y, in.DX, in.DY)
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

func (d *iosSim) do(op iossim.Op) error {
	_, err := d.call(op)
	return err
}

// press puts the finger down.
func (d *iosSim) press(x, y float64) error {
	d.down, d.downAt, d.x, d.y = true, time.Now(), x, y
	return d.do(iossim.Op{Op: iossim.OpTouch, X: x, Y: y})
}

// glide moves the finger that is down, in steps when it is far.
func (d *iosSim) glide(x, y float64) error {
	fromX, fromY := d.x, d.y
	if x == fromX && y == fromY {
		return nil
	}
	steps := 1
	if far := math.Hypot(x-fromX, y-fromY); far > glideJump {
		steps = int(math.Ceil(far / glideJump * 2))
	}
	for i := 1; i <= steps; i++ {
		if steps > 1 {
			time.Sleep(glideStep)
		}
		part := float64(i) / float64(steps)
		d.x, d.y = fromX+(x-fromX)*part, fromY+(y-fromY)*part
		if err := d.do(iossim.Op{Op: iossim.OpTouch, X: d.x, Y: d.y}); err != nil {
			return err
		}
	}
	return nil
}

// lift takes the finger off.
func (d *iosSim) lift() error {
	if held := time.Since(d.downAt); held < touchTime {
		time.Sleep(touchTime - held)
	}
	d.down = false
	return d.do(iossim.Op{Op: iossim.OpTouch, X: d.x, Y: d.y, Up: true})
}

// scroll drags the content by wheel lines, starting at the pointer and staying off the edges, which are the system's.
func (d *iosSim) scroll(x, y float64, dx, dy int) error {
	if d.down || dx == 0 && dy == 0 {
		return nil
	}
	end := func(from float64, lines int) float64 {
		if lines == 0 {
			return from
		}
		return min(max(from-float64(lines)/scrollLines, 0.08), 0.92)
	}
	if err := d.press(x, y); err != nil {
		return err
	}
	err := d.glide(end(x, dx), end(y, dy))
	time.Sleep(restTime)
	return errors.Join(err, d.lift())
}

// Keys of the USB HID keyboard page.
const (
	usageA         = 0x04
	usage1         = 0x1e
	usage0         = 0x27
	usageEnter     = 0x28
	usageSpace     = 0x2c
	usageLeftShift = 0xe1
	usageLeftCmd   = 0xe3
)

var hidKeys = map[string]uint32{
	protocol.RemoteKeyEnter:     usageEnter,
	protocol.RemoteKeyEscape:    0x29,
	protocol.RemoteKeyBackspace: 0x2a,
	protocol.RemoteKeyTab:       0x2b,
	protocol.RemoteKeySpace:     usageSpace,
	protocol.RemoteKeyDelete:    0x4c,
	protocol.RemoteKeyEnd:       0x4d,
	protocol.RemoteKeyPageUp:    0x4b,
	protocol.RemoteKeyPageDown:  0x4e,
	protocol.RemoteKeyRight:     0x4f,
	protocol.RemoteKeyLeft:      0x50,
	protocol.RemoteKeyDown:      0x51,
	protocol.RemoteKeyUp:        0x52,
}

var hidModifiers = map[string]uint32{
	protocol.RemoteModCtrl:  0xe0,
	protocol.RemoteModShift: usageLeftShift,
	protocol.RemoteModAlt:   0xe2,
	protocol.RemoteModMeta:  usageLeftCmd,
}

// The keys right of the letters on a US keyboard, from usage 0x2d on, without and with shift; 0x32 is not on it.
const (
	punctuation        = "-=[]\\\x00;'`,./"
	shiftedPunctuation = "_+{}|\x00:\"~<>?"
	shiftedDigits      = "!@#$%^&*()"
)

// charKey is the key that types r on a US keyboard.
func charKey(r rune) (usage uint32, shift, ok bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return usageA + uint32(r-'a'), false, true
	case r >= 'A' && r <= 'Z':
		return usageA + uint32(r-'A'), true, true
	case r >= '1' && r <= '9':
		return usage1 + uint32(r-'1'), false, true
	case r == '0':
		return usage0, false, true
	case r == ' ':
		return usageSpace, false, true
	case r == '\n':
		return usageEnter, false, true
	case r <= 0 || r > '~':
		return 0, false, false
	}
	if i := strings.IndexRune(shiftedDigits, r); i >= 0 {
		return usage1 + uint32(i), true, true
	}
	if i := strings.IndexRune(punctuation, r); i >= 0 {
		return 0x2d + uint32(i), false, true
	}
	if i := strings.IndexRune(shiftedPunctuation, r); i >= 0 {
		return 0x2d + uint32(i), true, true
	}
	return 0, false, false
}

// chord presses a key while others are held.
func (d *iosSim) chord(usage uint32, held ...uint32) error {
	var errs []error
	for _, k := range append(held, usage) {
		errs = append(errs, d.do(iossim.Op{Op: iossim.OpKey, Usage: k}))
	}
	errs = append(errs, d.do(iossim.Op{Op: iossim.OpKey, Usage: usage, Up: true}))
	for _, k := range slices.Backward(held) {
		errs = append(errs, d.do(iossim.Op{Op: iossim.OpKey, Usage: k, Up: true}))
	}
	return errors.Join(errs...)
}

func (d *iosSim) pressKey(key string, modifiers []string) error {
	if key == protocol.RemoteKeyHome {
		return d.do(iossim.Op{Op: iossim.OpHome})
	}
	// Command with an arrow turns the device, as in Simulator.app.
	if len(modifiers) == 1 && modifiers[0] == protocol.RemoteModMeta && (key == protocol.RemoteKeyLeft || key == protocol.RemoteKeyRight) {
		return d.turn(key == protocol.RemoteKeyLeft)
	}
	usage, named := hidKeys[key]
	var held []uint32
	for _, m := range modifiers {
		if k, ok := hidModifiers[m]; ok && !slices.Contains(held, k) {
			held = append(held, k)
		}
	}
	if !named {
		r := []rune(key)
		if len(r) != 1 {
			return fmt.Errorf("a simulator has no key %q", key)
		}
		var shift, ok bool
		if usage, shift, ok = charKey(r[0]); !ok {
			if len(held) > 0 {
				return fmt.Errorf("a simulator has no key %q", key)
			}
			return d.typeText(key)
		}
		if shift && !slices.Contains(held, uint32(usageLeftShift)) {
			held = append(held, usageLeftShift)
		}
	}
	return d.chord(usage, held...)
}

// turn rotates the device by a quarter.
func (d *iosSim) turn(left bool) error {
	round := []int{iossim.Portrait, iossim.LandscapeLeft, iossim.UpsideDown, iossim.LandscapeRight}
	step := 1
	if !left {
		step = len(round) - 1
	}
	next := round[(slices.Index(round, d.orientation)+step)%len(round)]
	if err := d.do(iossim.Op{Op: iossim.OpRotate, Orientation: next}); err != nil {
		return err
	}
	d.orientation = next
	return nil
}

// typeText types on the simulator's hardware keyboard. Text with a character that keyboard lacks is pasted, which replaces the simulator's own clipboard.
func (d *iosSim) typeText(text string) error {
	if strings.ContainsFunc(text, func(r rune) bool { _, _, ok := charKey(r); return !ok }) {
		ctx, cancel := context.WithTimeout(context.Background(), simctlTimeout)
		defer cancel()
		if _, err := d.ctl.run(ctx, text, filepath.Join(d.developer, "usr", "bin", "simctl"), "pbcopy", d.udid); err != nil {
			return err
		}
		v, _, _ := charKey('v')
		return d.chord(v, usageLeftCmd)
	}
	for _, r := range text {
		usage, shift, _ := charKey(r)
		var held []uint32
		if shift {
			held = append(held, usageLeftShift)
		}
		if err := d.chord(usage, held...); err != nil {
			return err
		}
	}
	return nil
}
