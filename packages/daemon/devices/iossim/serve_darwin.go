//go:build darwin && !ios

package iossim

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	coreSimulator = "/Library/Developer/PrivateFrameworks/CoreSimulator.framework/CoreSimulator"
	hidClient     = "_TtC12SimulatorKit24SimDeviceLegacyHIDClient"
	inputTimeout  = 2 * time.Second

	pixelsBGRA = 'B'<<24 | 'G'<<16 | 'R'<<8 | 'A'

	// The parts of a simulator that take input, as Indigo names them.
	targetTouch  = 0x32
	targetButton = 0x33
	buttonHome   = 0x0

	mouseDown = 1
	mouseUp   = 2
	pressed   = 1
	released  = 2
)

// SimulatorKit is where the Xcode with that developer directory keeps the framework, "" when it has none: next to it since Xcode 27, inside before.
func SimulatorKit(developer string) string {
	for _, dir := range []string{"../SharedFrameworks", "Library/PrivateFrameworks"} {
		p := filepath.Join(developer, dir, "SimulatorKit.framework", "SimulatorKit")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

type point struct{ x, y float64 }

type simulator struct {
	device, hid objc.ID
	// display is the port with the main screen's framebuffer.
	display     objc.ID
	orientation int
	sent        chan string
	done        objc.Block

	// CGSize travels in the same registers as its two numbers.
	touch  func(at, second *point, target uint32, event uintptr, width, height float64, edge uint32) uintptr
	button func(source, state, target uint32) uintptr
	key    func(usage, state uint32) uintptr
	queue  func(priority, flags uintptr) uintptr
	mach   func(msg unsafe.Pointer, option int32, sendSize, receiveSize, receiveName, timeout, notify uint32) int32

	lock, unlock       func(surface uintptr, options uint32, seed unsafe.Pointer) int32
	base               func(surface uintptr) unsafe.Pointer
	stride, wide, high func(surface uintptr) uintptr
	format             func(surface uintptr) uint32
}

// Serve answers the operations read from in for the booted simulator udid, with the frameworks of the Xcode whose developer directory is given, until in ends.
func Serve(in io.Reader, out io.Writer, developer, udid string) error {
	// An autorelease pool belongs to its thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s, err := open(developer, udid)
	if err != nil {
		return err
	}
	return serve(in, out, s)
}

func open(developer, udid string) (*simulator, error) {
	s := &simulator{orientation: Portrait, sent: make(chan string, 1)}
	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		return nil, err
	}
	if _, err := purego.Dlopen(coreSimulator, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		return nil, errors.New("CoreSimulator is not installed; open Xcode once to install it")
	}
	path := SimulatorKit(developer)
	if path == "" {
		return nil, fmt.Errorf("the Xcode in %s has no simulators", developer)
	}
	kit, err := purego.Dlopen(path, purego.RTLD_NOW)
	if err != nil {
		return nil, fmt.Errorf("load SimulatorKit: %w", err)
	}
	surface, err := purego.Dlopen("/System/Library/Frameworks/IOSurface.framework/IOSurface", purego.RTLD_NOW)
	if err != nil {
		return nil, err
	}
	for _, f := range []struct {
		fn   any
		lib  uintptr
		name string
	}{
		{&s.touch, kit, "IndigoHIDMessageForMouseNSEvent"},
		{&s.button, kit, "IndigoHIDMessageForButton"},
		{&s.key, kit, "IndigoHIDMessageForKeyboardArbitrary"},
		{&s.queue, purego.RTLD_DEFAULT, "dispatch_get_global_queue"},
		{&s.mach, purego.RTLD_DEFAULT, "mach_msg"},
		{&s.lock, surface, "IOSurfaceLock"},
		{&s.unlock, surface, "IOSurfaceUnlock"},
		{&s.base, surface, "IOSurfaceGetBaseAddress"},
		{&s.stride, surface, "IOSurfaceGetBytesPerRow"},
		{&s.wide, surface, "IOSurfaceGetWidth"},
		{&s.high, surface, "IOSurfaceGetHeight"},
		{&s.format, surface, "IOSurfaceGetPixelFormat"},
	} {
		addr, err := purego.Dlsym(f.lib, f.name)
		if err != nil {
			return nil, fmt.Errorf("this Xcode's simulators work differently: %s is missing", f.name)
		}
		purego.RegisterFunc(f.fn, addr)
	}
	defer pool()()
	if s.device, err = findDevice(developer, udid); err != nil {
		return nil, err
	}
	s.device.Send(sel("retain"))
	if !s.booted() {
		return nil, errNotBooted
	}
	class := objc.GetClass(hidClient)
	if class == 0 {
		return nil, errors.New("this Xcode's simulators take input differently")
	}
	var problem objc.ID
	s.hid = objc.ID(class).Send(sel("alloc")).Send(sel("initWithDevice:error:"), s.device, unsafe.Pointer(&problem))
	if s.hid == 0 {
		return nil, fmt.Errorf("no input to the simulator: %s", describe(problem))
	}
	s.done = objc.NewBlock(func(_ objc.Block, problem objc.ID) {
		msg := ""
		if problem != 0 {
			msg = describe(problem)
		}
		s.sent <- msg
	})
	return s, nil
}

var errNotBooted = errors.New("the simulator is not booted")

func sel(name string) objc.SEL { return objc.RegisterName(name) }

// pool collects what the frameworks return until the function it returns is called.
func pool() (drain func()) {
	p := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("alloc")).Send(sel("init"))
	return func() { p.Send(sel("drain")) }
}

func nsString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), s)
}

func goString(id objc.ID) string {
	if id == 0 {
		return ""
	}
	return objc.Send[string](id, sel("UTF8String"))
}

func describe(problem objc.ID) string {
	if problem == 0 {
		return "unknown error"
	}
	return goString(problem.Send(sel("localizedDescription")))
}

func value(of objc.ID, key string) objc.ID { return of.Send(sel("valueForKey:"), nsString(key)) }

func each(array objc.ID, visit func(objc.ID) (stop bool)) {
	for i := range objc.Send[uint64](array, sel("count")) {
		if visit(array.Send(sel("objectAtIndex:"), i)) {
			return
		}
	}
}

func responds(id objc.ID, name string) bool {
	return id != 0 && objc.Send[bool](id, sel("respondsToSelector:"), sel(name))
}

func findDevice(developer, udid string) (objc.ID, error) {
	var problem objc.ID
	service := objc.ID(objc.GetClass("SimServiceContext")).Send(sel("sharedServiceContextForDeveloperDir:error:"), nsString(developer), unsafe.Pointer(&problem))
	if service == 0 {
		return 0, fmt.Errorf("CoreSimulator did not start: %s", describe(problem))
	}
	set := service.Send(sel("defaultDeviceSetWithError:"), unsafe.Pointer(&problem))
	if set == 0 {
		return 0, fmt.Errorf("CoreSimulator did not start: %s", describe(problem))
	}
	var found objc.ID
	each(value(set, "devices"), func(d objc.ID) bool {
		if strings.EqualFold(goString(value(d, "UDID").Send(sel("UUIDString"))), udid) {
			found = d
		}
		return found != 0
	})
	if found == 0 {
		return 0, errors.New("there is no simulator with this ID any more")
	}
	return found, nil
}

func (s *simulator) booted() bool { return goString(value(s.device, "stateString")) == "Booted" }

func (s *simulator) do(op Op) (*image.RGBA, error) {
	defer pool()()
	if !s.booted() {
		return nil, errNotBooted
	}
	switch op.Op {
	case OpCapture:
		return s.capture()
	case OpTouch:
		var at point
		at.x, at.y = unturn(quarterTurns(s.orientation), op.X, op.Y)
		// Indigo has no moved finger: another down at a new place is one.
		event := uintptr(mouseDown)
		if op.Up {
			event = mouseUp
		}
		return nil, s.send(s.touch(&at, nil, targetTouch, event, 1, 1, 0))
	case OpHome:
		if err := s.send(s.button(buttonHome, pressed, targetButton)); err != nil {
			return nil, err
		}
		time.Sleep(80 * time.Millisecond)
		return nil, s.send(s.button(buttonHome, released, targetButton))
	case OpKey:
		state := uint32(pressed)
		if op.Up {
			state = released
		}
		return nil, s.send(s.key(op.Usage, state))
	case OpRotate:
		return nil, s.rotate(op.Orientation)
	}
	return nil, fmt.Errorf("unknown operation %q", op.Op)
}

// send gives the simulator a message, which it frees, and waits until it took it.
func (s *simulator) send(msg uintptr) error {
	if msg == 0 {
		return errors.New("the simulator does not know this input")
	}
	// The answer to a message that was given up on.
	select {
	case <-s.sent:
	default:
	}
	s.hid.Send(sel("sendWithMessage:freeWhenDone:completionQueue:completion:"), msg, true, s.queue(0, 0), s.done)
	select {
	case problem := <-s.sent:
		if problem != "" {
			return errors.New(problem)
		}
		return nil
	case <-time.After(inputTimeout):
		return errors.New("the simulator did not take the input")
	}
}

// framebuffer is the surface the simulator draws its main screen into. The ports are proxies, a new object for each lookup, so the one that has a picture is kept.
func (s *simulator) framebuffer() objc.ID {
	if s.display != 0 {
		if surface := s.display.Send(sel("framebufferSurface")); surface != 0 {
			return surface
		}
		s.display.Send(sel("release"))
		s.display = 0
	}
	var surface objc.ID
	each(value(value(s.device, "io"), "ioPorts"), func(port objc.ID) bool {
		if !responds(port, "descriptor") {
			return false
		}
		d := port.Send(sel("descriptor"))
		if !responds(d, "framebufferSurface") {
			return false
		}
		if surface = d.Send(sel("framebufferSurface")); surface != 0 {
			s.display = d.Send(sel("retain"))
		}
		return surface != 0
	})
	return surface
}

const readOnly = 1

func (s *simulator) capture() (*image.RGBA, error) {
	surface := uintptr(s.framebuffer())
	if surface == 0 {
		return nil, errors.New("the simulator shows no picture yet")
	}
	if f := s.format(surface); f != pixelsBGRA {
		return nil, fmt.Errorf("the simulator draws in the unknown format %#x", f)
	}
	if code := s.lock(surface, readOnly, nil); code != 0 {
		return nil, fmt.Errorf("the simulator's picture cannot be read (%#x)", code)
	}
	defer s.unlock(surface, readOnly, nil)
	stride, w, h := int(s.stride(surface)), int(s.wide(surface)), int(s.high(surface))
	base := s.base(surface)
	if base == nil || w <= 0 || h <= 0 || stride < w*4 {
		return nil, errors.New("the simulator shows no picture yet")
	}
	return turnBGRA(unsafe.Slice((*byte)(base), stride*h), stride, w, h, quarterTurns(s.orientation)), nil
}

// rotate sends the message Simulator.app sends to SpringBoard when its user turns the device, in the format that idb documents.
func (s *simulator) rotate(orientation int) error {
	if orientation < Portrait || orientation > LandscapeRight {
		return fmt.Errorf("unknown orientation %d", orientation)
	}
	port := objc.Send[uint32](s.device, sel("lookup:error:"), nsString("PurpleWorkspacePort"), unsafe.Pointer(nil))
	if port == 0 {
		return errors.New("the simulator is not ready to turn")
	}
	const (
		copySend       = 19
		eventMessage   = 0x7b
		orientedEvent  = 50 | 0x20000
		size           = 108
		sendAndTimeout = 0x1 | 0x10
	)
	msg := make([]byte, 112)
	for at, v := range map[int]uint32{0: copySend, 4: size, 8: port, 20: eventMessage, 0x18: orientedEvent, 0x48: 4, 0x4c: uint32(orientation)} {
		binary.LittleEndian.PutUint32(msg[at:], v)
	}
	if code := s.mach(unsafe.Pointer(&msg[0]), sendAndTimeout, size, 0, 0, uint32(inputTimeout.Milliseconds()), 0); code != 0 {
		return fmt.Errorf("the simulator did not turn (%#x)", code)
	}
	s.orientation = orientation
	return nil
}
