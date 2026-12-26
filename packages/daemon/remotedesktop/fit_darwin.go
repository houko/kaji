//go:build darwin && !ios

package remotedesktop

import (
	"errors"
	"image"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/go-vgo/robotgo/darwin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type (
	cgSize struct{ Width, Height float64 }
	cgRect struct {
		Origin cgPoint
		Size   cgSize
	}
)

const (
	// The types of AXValue.
	axPoint, axSize = 1, 2
	cfUTF8          = 0x08000100
	// axTimeout bounds each question to an app that hangs, in seconds.
	axTimeout = 1
	// A smaller window is a palette or a panel, which keeps its size.
	fitMinWidth, fitMinHeight = 320, 240
)

// ax is the part of the Accessibility API that places windows, which robotgo lacks: it only reads where they are.
var ax struct {
	once    sync.Once
	ok      bool
	app     func(pid int32) uintptr
	timeout func(el uintptr, seconds float32) int32
	get     func(el, attr uintptr, out *uintptr) int32
	set     func(el, attr, value uintptr) int32
	value   func(kind uint32, p unsafe.Pointer) uintptr
	read    func(value uintptr, kind uint32, p unsafe.Pointer) bool
	equal   func(a, b uintptr) bool
	truth   func(uintptr) bool
	release func(uintptr)

	focused, main, position, size, subrole, standard, fullScreen uintptr
}

func loadAX() bool {
	ax.once.Do(func() {
		var libs [3]uintptr
		for i, path := range []string{
			"/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices",
			"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation",
			// NSScreen says what the menu bar and the Dock leave free.
			"/System/Library/Frameworks/AppKit.framework/AppKit",
		} {
			var err error
			if libs[i], err = purego.Dlopen(path, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
				return
			}
		}
		as, cf := libs[0], libs[1]
		purego.RegisterLibFunc(&ax.app, as, "AXUIElementCreateApplication")
		purego.RegisterLibFunc(&ax.timeout, as, "AXUIElementSetMessagingTimeout")
		purego.RegisterLibFunc(&ax.get, as, "AXUIElementCopyAttributeValue")
		purego.RegisterLibFunc(&ax.set, as, "AXUIElementSetAttributeValue")
		purego.RegisterLibFunc(&ax.value, as, "AXValueCreate")
		purego.RegisterLibFunc(&ax.read, as, "AXValueGetValue")
		purego.RegisterLibFunc(&ax.equal, cf, "CFEqual")
		purego.RegisterLibFunc(&ax.truth, cf, "CFBooleanGetValue")
		purego.RegisterLibFunc(&ax.release, cf, "CFRelease")
		var str func(alloc uintptr, s string, encoding uint32) uintptr
		purego.RegisterLibFunc(&str, cf, "CFStringCreateWithCString")
		for name, at := range map[string]*uintptr{
			"AXFocusedWindow": &ax.focused, "AXMainWindow": &ax.main, "AXPosition": &ax.position, "AXSize": &ax.size,
			"AXSubrole": &ax.subrole, "AXStandardWindow": &ax.standard, "AXFullScreen": &ax.fullScreen,
		} {
			*at = str(0, name, cfUTF8)
		}
		ax.ok = true
	})
	return ax.ok
}

// macWindow is a window of any app, held until it is released.
type macWindow uintptr

// frontWindow is the window of the app in front, 0 when that has none of a real size, as while only a panel or a dialog is open.
func frontWindow() macWindow {
	_, _, pid := darwin.GetActiveApp()
	if pid <= 0 {
		return 0
	}
	app := ax.app(int32(pid))
	if app == 0 {
		return 0
	}
	defer ax.release(app)
	ax.timeout(app, axTimeout)
	for _, attr := range []uintptr{ax.focused, ax.main} {
		var el uintptr
		if ax.get(app, attr, &el) != 0 || el == 0 {
			continue
		}
		w := macWindow(el)
		if r, ok := w.bounds(); ok && r.Dx() >= fitMinWidth && r.Dy() >= fitMinHeight && w.standard() {
			return w
		}
		w.release()
	}
	return 0
}

func (w macWindow) release() { ax.release(uintptr(w)) }

func (w macWindow) standard() bool {
	var v uintptr
	if ax.get(uintptr(w), ax.subrole, &v) != 0 || v == 0 {
		return false
	}
	defer ax.release(v)
	return ax.equal(v, ax.standard)
}

func (w macWindow) isFullScreen() bool {
	var v uintptr
	if ax.get(uintptr(w), ax.fullScreen, &v) != 0 || v == 0 {
		return false
	}
	defer ax.release(v)
	return ax.truth(v)
}

func (w macWindow) bounds() (image.Rectangle, bool) {
	at, size := new(cgPoint), new(cgSize)
	read := func(attr uintptr, kind uint32, out unsafe.Pointer) bool {
		var v uintptr
		if ax.get(uintptr(w), attr, &v) != 0 || v == 0 {
			return false
		}
		defer ax.release(v)
		return ax.read(v, kind, out)
	}
	if !read(ax.position, axPoint, unsafe.Pointer(at)) || !read(ax.size, axSize, unsafe.Pointer(size)) {
		return image.Rectangle{}, false
	}
	return image.Rect(int(at.X), int(at.Y), int(at.X+size.Width), int(at.Y+size.Height)), true
}

// setBounds sets the size once more after the place, since macOS cuts a window to the display it is on while it is sized.
func (w macWindow) setBounds(r image.Rectangle) {
	at, size := &cgPoint{float64(r.Min.X), float64(r.Min.Y)}, &cgSize{float64(r.Dx()), float64(r.Dy())}
	set := func(attr uintptr, kind uint32, in unsafe.Pointer) {
		if v := ax.value(kind, in); v != 0 {
			ax.set(uintptr(w), attr, v)
			ax.release(v)
		}
	}
	set(ax.size, axSize, unsafe.Pointer(size))
	set(ax.position, axPoint, unsafe.Pointer(at))
	set(ax.size, axSize, unsafe.Pointer(size))
}

// roomOn is the part of d that neither the menu bar nor the Dock covers.
func roomOn(d protocol.RemoteDisplay) image.Rectangle {
	all := image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height)
	room := all
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	screens := objc.ID(objc.GetClass("NSScreen")).Send(objc.RegisterName("screens"))
	// AppKit counts up from the bottom of the first screen.
	var top float64
	for i := range objc.Send[uint](screens, objc.RegisterName("count")) {
		screen := screens.Send(objc.RegisterName("objectAtIndex:"), i)
		frame := objc.Send[cgRect](screen, objc.RegisterName("frame"))
		if i == 0 {
			top = frame.Size.Height
		}
		flip := func(r cgRect) image.Rectangle {
			y := top - r.Origin.Y - r.Size.Height
			return image.Rect(int(r.Origin.X), int(y), int(r.Origin.X+r.Size.Width), int(y+r.Size.Height))
		}
		if flip(frame) == all {
			room = flip(objc.Send[cgRect](screen, objc.RegisterName("visibleFrame")))
		}
	}
	return room
}

// macFitted is the window in front in the shape of a client's screen.
type macFitted struct {
	display protocol.RemoteDisplay
	w, h    int

	// win is 0 once it was given its place back.
	win macWindow
	// was is where the window was before, and set where it went.
	was, set image.Rectangle
}

func (*macBackend) FitWindow(d protocol.RemoteDisplay, w, h int) (FittedWindow, error) {
	if !loadAX() {
		return nil, errNoFit
	}
	win := frontWindow()
	if win == 0 {
		return nil, errNoWindow
	}
	if win.isFullScreen() {
		win.release()
		return nil, errors.New("the window in front on this computer is full screen and keeps its size")
	}
	f := &macFitted{display: d, w: w, h: h}
	f.take(win)
	return f, nil
}

// take fits win and keeps it until Restore.
func (f *macFitted) take(win macWindow) {
	f.win = win
	f.was, _ = win.bounds()
	room := roomOn(f.display)
	win.setBounds(fitPlace(f.was, fitSize(f.w, f.h, room.Size()), room))
	f.set, _ = win.bounds()
	// An app may keep its window larger than asked, which then reaches past the edge.
	if f.set.Max.X > room.Max.X || f.set.Max.Y > room.Max.Y {
		win.setBounds(fitPlace(f.set, f.set.Size(), room))
		f.set, _ = win.bounds()
	}
}

func (f *macFitted) Bounds() (image.Rectangle, bool) {
	if front := frontWindow(); front != 0 {
		if f.win != 0 && ax.equal(uintptr(front), uintptr(f.win)) || front.isFullScreen() {
			front.release()
		} else {
			f.Restore()
			f.take(front)
		}
	}
	if f.win == 0 {
		return image.Rectangle{}, false
	}
	return f.win.bounds()
}

func (f *macFitted) Restore() {
	if f.win == 0 {
		return
	}
	if now, ok := f.win.bounds(); ok && now == f.set {
		f.win.setBounds(f.was)
	}
	f.win.release()
	f.win = 0
}
