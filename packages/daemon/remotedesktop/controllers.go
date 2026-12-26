package remotedesktop

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const maxPooledShotPixBytes = SessionShotSide * SessionShotSide * 4

var sessionShotImgPool = sync.Pool{
	New: func() any {
		return &image.RGBA{}
	},
}

func getPooledShotRGBA(w, h int) *image.RGBA {
	img := sessionShotImgPool.Get().(*image.RGBA)
	need := w * h * 4
	if cap(img.Pix) < need {
		img.Pix = make([]uint8, need)
	} else {
		img.Pix = img.Pix[:need]
	}
	img.Stride = w * 4
	img.Rect = image.Rect(0, 0, w, h)
	return img
}

func putPooledShotRGBA(img *image.RGBA) {
	if img != nil && cap(img.Pix) <= maxPooledShotPixBytes {
		sessionShotImgPool.Put(img)
	}
}

const (
	// SessionShotSide caps the longer side of a session's screenshot, in pixels; coordinates the session sends back are in that picture's pixels.
	SessionShotSide = 1280
	// defaultSessionIdle is how long a session counts as controlling the computer after its last computer_* call.
	defaultSessionIdle = 15 * time.Second
	sessionShotQuality = 80
)

// Errors a session sees from the computer_* tools.
var (
	ErrSessionsDisabled = errors.New("computer use is disabled in Kaji settings on this computer; the user can turn on \"Let sessions control this computer\" there")
	ErrSessionBlocked   = errors.New("the user ended this session's control of the computer; do not try again unless the user asks you to")
)

// Session is a session operating the computer through the computer_* tools.
type Controller struct {
	ID string
	// Name is how the host's notice names it: its bot's or its own title.
	Name string
	// Owner is who the user stops with Disconnect: "bot:<id>" for any of a bot's sessions, so the bot cannot carry on from another chat; empty for the session alone.
	Owner string
}

// owner is the key Disconnect blocks a by.
func (a Controller) owner() string {
	if a.Owner != "" {
		return a.Owner
	}
	return a.ID
}

type controlState struct {
	name      string
	owner     string
	startedAt time.Time
	timer     *time.Timer
}

// SessionShot is a screenshot taken for a session, scaled so its longer side is at most SessionShotSide.
type SessionShot struct {
	JPEG          []byte
	Width, Height int
	Display       protocol.RemoteDisplay
	// CursorX and CursorY place the pointer in the picture, -1 when it is on another display.
	CursorX, CursorY int
}

// sessionShotSize is the picture a session sees of display d: the display's own size fitted into SessionShotSide, so a click maps back to the same place whatever the capture's pixel density.
func sessionShotSize(d protocol.RemoteDisplay) (int, int) {
	return frameSize(d.Width, d.Height, SessionShotSide, SessionShotSide)
}

// sessionCheck refuses a session while computer use is off or after the user ended its control (of it or of its bot).
func (s *Service) sessionCheck(a Controller) error {
	if !s.opts.SessionsEnabled() {
		return ErrSessionsDisabled
	}
	s.mu.Lock()
	blocked := s.blocked[a.owner()]
	s.mu.Unlock()
	if blocked {
		return ErrSessionBlocked
	}
	return nil
}

// touchSession counts a as controlling the computer for the next SessionIdle, announcing it when it starts.
func (s *Service) touchSession(a Controller) {
	s.mu.Lock()
	if sess := s.controllers[a.ID]; sess != nil {
		sess.timer.Reset(s.opts.SessionIdle)
		sess.name, sess.owner = a.Name, a.owner()
		s.mu.Unlock()
		return
	}
	sess := &controlState{name: a.Name, owner: a.owner(), startedAt: time.Now()}
	sess.timer = time.AfterFunc(s.opts.SessionIdle, func() { s.endSession(a.ID, sess) })
	s.controllers[a.ID] = sess
	s.mu.Unlock()
	s.notify()
}

// endSession drops a session's control once it has been idle for SessionIdle, unless a newer one replaced it.
func (s *Service) endSession(id string, sess *controlState) {
	s.mu.Lock()
	if s.controllers[id] != sess {
		s.mu.Unlock()
		return
	}
	delete(s.controllers, id)
	s.mu.Unlock()
	s.notify()
}

// endSessions drops every session's control, blocking those sessions from the computer when block is set.
func (s *Service) endSessions(block bool) bool {
	// Waits for a session's step in progress, which cannot start again once the owner is blocked.
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	for id := range s.controls {
		s.dropControls(id)
	}
	s.mu.Lock()
	ended := len(s.controllers) > 0
	for _, sess := range s.controllers {
		sess.timer.Stop()
		if block {
			s.blocked[sess.owner] = true
		}
	}
	clear(s.controllers)
	s.mu.Unlock()
	return ended
}

// SessionsTurnedOff ends every session's control and forgets which sessions the user stopped, so turning computer use back on lets them in again.
func (s *Service) SessionsTurnedOff() {
	ended := s.endSessions(false)
	s.mu.Lock()
	clear(s.blocked)
	s.mu.Unlock()
	if ended {
		s.notify()
	}
}

// SessionDisplays lists the displays a session can look at.
func (s *Service) SessionDisplays(a Controller) ([]protocol.RemoteDisplay, error) {
	if err := s.sessionCheck(a); err != nil {
		return nil, err
	}
	ds := s.displays()
	if len(ds) == 0 {
		_, err := s.admit(0)
		return nil, err
	}
	return ds, nil
}

// SessionScreenshot captures display displayID (0 for the primary) for a session.
func (s *Service) SessionScreenshot(a Controller, displayID int) (SessionShot, error) {
	d, err := s.admitShot(a, displayID)
	if err != nil {
		return SessionShot{}, err
	}
	capture, d, err := s.capture(d)
	if err != nil {
		return SessionShot{}, err
	}
	w, h := sessionShotSize(d)
	pic := capture
	var pooledPic *image.RGBA
	if capture.Bounds().Dx() != w || capture.Bounds().Dy() != h {
		pooledPic = getPooledShotRGBA(w, h)
		scaleInto(pooledPic, capture)
		pic = pooledPic
	}
	buf := jpegBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	err = jpeg.Encode(flushableBuffer{buf}, pic, &jpeg.Options{Quality: sessionShotQuality})
	if pooledPic != nil {
		putPooledShotRGBA(pooledPic)
	}
	var jpegBytes []byte
	if err == nil {
		jpegBytes = bytes.Clone(buf.Bytes())
	}
	putJPEGBuf(buf)
	if err != nil {
		return SessionShot{}, err
	}
	cx, cy := s.cursorIn(d, w, h)
	return SessionShot{JPEG: jpegBytes, Width: w, Height: h, Display: d, CursorX: cx, CursorY: cy}, nil
}

// admitShot checks a and starts or extends its session for a screenshot of display displayID, as one step against StopAll.
func (s *Service) admitShot(a Controller, displayID int) (protocol.RemoteDisplay, error) {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if err := s.sessionCheck(a); err != nil {
		return protocol.RemoteDisplay{}, err
	}
	d, err := s.admit(displayID)
	if err != nil {
		return d, listHint(err)
	}
	s.touchSession(a)
	return d, nil
}

// SessionInput posts one input for a session on display displayID (0 for the primary). in.X and in.Y are pixels of that display's SessionScreenshot, not fractions.
func (s *Service) SessionInput(a Controller, displayID int, in protocol.RemoteDesktopInput) error {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if err := s.sessionCheck(a); err != nil {
		return err
	}
	d, ok := pickDisplay(s.displays(), displayID)
	if !ok {
		_, err := s.admit(displayID)
		return listHint(err)
	}
	if in.Kind != protocol.RemoteInputKey && in.Kind != protocol.RemoteInputText {
		w, h := sessionShotSize(d)
		if in.X < 0 || in.Y < 0 || in.X > float64(w-1) || in.Y > float64(h-1) {
			return fmt.Errorf("(%g, %g) is outside the %dx%d screenshot of display %d", in.X, in.Y, w, h, d.ID)
		}
		in.X, in.Y = pixelFraction(in.X, w), pixelFraction(in.Y, h)
	}
	s.touchSession(a)
	return s.apply(d, in)
}

// listHint adds how to find the displays to a refusal of one that is not there.
func listHint(err error) error {
	if errors.Is(err, ErrNoScreenGrant) {
		return err
	}
	return fmt.Errorf("%w; computer_displays lists the displays", err)
}

// pixelFraction turns pixel v of a side of n pixels into the 0..1 fraction apply maps onto the display.
func pixelFraction(v float64, n int) float64 {
	if n <= 1 {
		return 0
	}
	return v / float64(n-1)
}
