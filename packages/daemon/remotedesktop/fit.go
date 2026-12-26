package remotedesktop

import (
	"errors"
	"image"
	"math"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WindowFitter is a Backend that can give the window in front the shape of a client's screen, so that a phone shows one window at a readable size rather than a whole desktop.
type WindowFitter interface {
	// FitWindow gives the window in front a shape of w by h on display d, as large as fits, and brings it onto d. The window may keep a larger size of its own.
	FitWindow(d protocol.RemoteDisplay, w, h int) (FittedWindow, error)
}

// FittedWindow is a window FitWindow gave another shape.
type FittedWindow interface {
	// Bounds is where the window in front is now, in the OS's global input coordinates. A window that came to the front since gets the shape, and the one before it its own place back. ok is false while there is none, as after it was closed.
	Bounds() (r image.Rectangle, ok bool)
	// Restore gives the window its place back, unless someone moved it since.
	Restore()
}

// Why a window cannot be fitted.
var (
	errNoFit    = errors.New("this computer cannot fit a window to another screen")
	errNoWindow = errors.New("no window is in front on this computer")
)

// fitCheck is how often a stream looks where its window is.
const fitCheck = 500 * time.Millisecond

// CanFit reports whether the backend can fit a window.
func (s *Service) CanFit() bool {
	_, ok := s.opts.Backend.(WindowFitter)
	return ok
}

// fit fits the window in front on d to a client's screen of w by h. It ends the streams that show a fitted window first, which gives those their places back: two would fight over the same window. The caller holds fitMu.
func (s *Service) fit(clientID string, d protocol.RemoteDisplay, w, h int) (FittedWindow, error) {
	b, ok := s.opts.Backend.(WindowFitter)
	if !ok || d.IsDevice() {
		return nil, errNoFit
	}
	if _, input := s.opts.Backend.Permissions(); input == protocol.RemoteDesktopPermDenied {
		return nil, ErrNoInputGrant
	}
	s.stopWhere(func(st *stream) bool { return st.fitted != nil && st.key.client == clientID }, "")
	s.stopWhere(func(st *stream) bool { return st.fitted != nil }, "another device fits this computer's windows to its screen now")
	return b.FitWindow(d, w, h)
}

// view is the part of the display st shows: its fitted window, or all of it.
func (st *stream) view() protocol.RemoteDisplay {
	if v := st.part.Load(); v != nil {
		return *v
	}
	return st.display
}

// look finds out where the fitted window is now.
func (st *stream) look() {
	if st.fitted == nil || time.Since(st.looked) < fitCheck {
		return
	}
	st.looked = time.Now()
	r, ok := st.fitted.Bounds()
	st.part.Store(partOf(st.display, r, ok))
}

// partOf is the part of d inside r, nil for all of it when r is not on it.
func partOf(d protocol.RemoteDisplay, r image.Rectangle, ok bool) *protocol.RemoteDisplay {
	r = r.Intersect(image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height))
	if !ok || r.Empty() {
		return nil
	}
	d.X, d.Y, d.Width, d.Height = r.Min.X, r.Min.Y, r.Dx(), r.Dy()
	return &d
}

// cropTo cuts view out of img, a picture of all of d.
func cropTo(img *image.RGBA, d, view protocol.RemoteDisplay) *image.RGBA {
	if view == d || d.Width <= 0 || d.Height <= 0 {
		return img
	}
	b := img.Bounds()
	at := func(x, y int) image.Point {
		return image.Pt(b.Min.X+(x-d.X)*b.Dx()/d.Width, b.Min.Y+(y-d.Y)*b.Dy()/d.Height)
	}
	r := image.Rectangle{Min: at(view.X, view.Y), Max: at(view.X+view.Width, view.Y+view.Height)}.Intersect(b)
	if r.Empty() {
		return img
	}
	return &image.RGBA{Pix: img.Pix[img.PixOffset(r.Min.X, r.Min.Y):], Stride: img.Stride, Rect: image.Rect(0, 0, r.Dx(), r.Dy())}
}

// Sizes of a fitted window's shorter side, in points: twice a phone's own reads well there and is as narrow as most windows can become.
const (
	fitScale    = 2
	fitShortMin = 640
	fitShortMax = 1200
)

// fitSize is the size of a window with the shape of a client's screen of w by h, inside room.
func fitSize(w, h int, room image.Point) image.Point {
	if w <= 0 || h <= 0 {
		return room
	}
	short := float64(min(w, h))
	scale := min(max(short*fitScale, fitShortMin), fitShortMax) / short
	scale = min(scale, float64(room.X)/float64(w), float64(room.Y)/float64(h))
	return image.Pt(int(math.Round(float64(w)*scale)), int(math.Round(float64(h)*scale)))
}

// fitPlace puts a window of size, now at r, inside room, moved as little as that takes.
func fitPlace(r image.Rectangle, size image.Point, room image.Rectangle) image.Rectangle {
	x := max(min(r.Min.X, room.Max.X-size.X), room.Min.X)
	y := max(min(r.Min.Y, room.Max.Y-size.Y), room.Min.Y)
	return image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)}
}
