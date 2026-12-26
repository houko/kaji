//go:build darwin && !ios

package windowshot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// Supported reports whether Front works on this platform.
const Supported = true

// CGWindowListCopyWindowInfo's options, and the sharing state of a window that is kept out of pictures.
const (
	onScreenOnly    = 1 << 0
	withoutDesktop  = 1 << 4
	sharingStateOff = 0
)

var (
	loadOnce    sync.Once
	loadErr     error
	listWindows func(options, relativeTo uint32) objc.ID
)

func load() error {
	loadOnce.Do(func() {
		if _, loadErr = purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); loadErr != nil {
			return
		}
		lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			loadErr = err
			return
		}
		purego.RegisterLibFunc(&listWindows, lib, "CGWindowListCopyWindowInfo")
	})
	return loadErr
}

// windows lists what is on the screen, front to back. The system tells it without the Screen Recording permission, all but the windows' titles.
func windows() ([]onScreen, error) {
	if err := load(); err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	sel := objc.RegisterName
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))
	list := listWindows(onScreenOnly|withoutDesktop, 0)
	if list == 0 {
		return nil, errors.New("macOS did not list the windows")
	}
	defer list.Send(sel("release"))
	class := objc.ID(objc.GetClass("NSString"))
	field := func(d objc.ID, key string) objc.ID {
		return d.Send(sel("objectForKey:"), class.Send(sel("stringWithUTF8String:"), key))
	}
	number := func(d objc.ID, key string) int {
		return int(objc.Send[int32](field(d, key), sel("intValue")))
	}
	var out []onScreen
	for i := range objc.Send[uint](list, sel("count")) {
		d := list.Send(sel("objectAtIndex:"), i)
		frame := field(d, "kCGWindowBounds")
		w := onScreen{
			number: number(d, "kCGWindowNumber"), pid: number(d, "kCGWindowOwnerPID"), layer: number(d, "kCGWindowLayer"),
			width:   objc.Send[float64](field(frame, "Width"), sel("doubleValue")),
			height:  objc.Send[float64](field(frame, "Height"), sel("doubleValue")),
			private: number(d, "kCGWindowSharingState") == sharingStateOff,
		}
		if name := field(d, "kCGWindowOwnerName"); name != 0 {
			w.app = objc.Send[string](name, sel("UTF8String"))
		}
		out = append(out, w)
	}
	return out, nil
}

// Front takes a picture of the window in front, without its shadow. front is the process ID of the app in front, 0 when it is not known. It needs the Screen Recording permission and waits for the system, so call it off the UI goroutine.
func Front(ctx context.Context, front int) (Picture, error) {
	all, err := windows()
	if err != nil {
		return Picture{}, err
	}
	w, err := pick(all, front, os.Getpid())
	if err != nil {
		return Picture{}, err
	}
	dir, err := os.MkdirTemp("", "kaji-window-")
	if err != nil {
		return Picture{}, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "window.png")
	// screencapture is macOS's own, uses the permission of the app that runs it, and now and then succeeds without writing a file while the window redraws.
	for range 2 {
		if err := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-o", "-l", strconv.Itoa(w.number), "-t", "png", file).Run(); err != nil {
			return Picture{}, fmt.Errorf("take a picture of %s: %w", w.app, err)
		}
		data, err := os.ReadFile(file)
		if err == nil && len(data) > 0 {
			return Picture{App: w.app, PNG: data}, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Picture{}, err
		}
	}
	return Picture{}, ErrNoWindow
}
