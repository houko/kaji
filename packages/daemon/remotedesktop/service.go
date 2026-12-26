package remotedesktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Defaults for a stream.
const (
	defaultQuality = 70
	// defaultInterval is the least time between two frames, about ten a second.
	defaultInterval = 100 * time.Millisecond
	// window is how many frames may be on their way before the client acks one, so a slow link gets fewer frames rather than a growing queue.
	window = 2
	// stallTimeout ends a stream whose client stopped acking.
	stallTimeout = 20 * time.Second
	// maxFrameSide caps a frame's longer side, whatever the client asks.
	maxFrameSide = 2560
	// inputGrantTTL is how long a seen input grant is trusted before it is checked again.
	inputGrantTTL = 2 * time.Second
)

// Errors a client sees when it cannot start a stream.
var (
	ErrDisabled      = errors.New("remote desktop is turned off on this computer; turn it on in Kaji's settings there")
	ErrNoScreenGrant = errors.New("this computer has not let Kaji record its screen; allow it in System Settings → Privacy & Security → Screen Recording")
	// ErrNoInputGrant is an input the OS would drop without a word: macOS discards posted events from a process without the Accessibility grant.
	ErrNoInputGrant = errors.New("this computer has not let Kaji control it; allow it in System Settings → Privacy & Security → Accessibility")
	ErrNoStream     = errors.New("no such remote desktop stream")
	errDeviceGone   = errors.New("this device is not attached any more")
)

// Owner is the client a stream belongs to.
type Owner struct {
	ClientID string
	Name     string
	// Send queues a binary frame on the client's socket and reports whether the socket still takes frames.
	Send func([]byte) bool
}

// Options configures a Service.
type Options struct {
	Backend Backend
	// Devices are the attached phones, tablets and emulators; nil is none.
	Devices Devices
	// Enabled reads the host's switch.
	Enabled func() bool
	// SessionsChanged hears the sessions whenever one starts or ends.
	SessionsChanged func([]protocol.RemoteDesktopSession)
	// Interval is the least time between frames; 0 is defaultInterval.
	Interval time.Duration
	// SessionsEnabled reads the host's switch for sessions operating the computer (DaemonConfig.SessionComputerUse).
	SessionsEnabled func() bool
	// SessionIdle is how long a session counts as controlling the computer after its last call; 0 is defaultSessionIdle.
	SessionIdle time.Duration
}

// Service runs the remote desktop streams of every client.
type Service struct {
	opts    Options
	mu      sync.Mutex
	streams map[streamKey]*stream
	// fitMu lets one stream at a time fit a window, from ending those that did before to being listed.
	fitMu sync.Mutex
	// inputMu orders input across streams, which all drive the same pointer; held is the button a drag holds down.
	inputMu sync.Mutex
	held    string
	// grantedAt is when the input grant was last seen, so a stream of moves does not ask the OS each time.
	grantedAt time.Time
	// sessionMu makes a session's check, session and input one step against StopAll, so once StopAll has returned no session it stopped acts again or shows as in control.
	sessionMu sync.Mutex
	// sessions are the sessions operating the computer now, by session ID; blocked are the owners (Session.Owner) the user stopped, until computer use is turned off.
	controllers map[string]*controlState
	blocked     map[string]bool
	// controls are what each session read last, by session ID, guarded by sessionMu.
	controls map[string]*controlSet
}

type streamKey struct {
	client string
	id     uint32
}

type stream struct {
	key       streamKey
	owner     Owner
	display   protocol.RemoteDisplay
	maxW      int
	maxH      int
	quality   int
	startedAt time.Time
	acks      chan uint64
	inputs    chan protocol.RemoteDesktopInput
	cancel    context.CancelFunc
	done      chan struct{}

	// fitted is the window the stream shows instead of the whole display, nil without one, and part where that is; looked is when it was found out.
	fitted FittedWindow
	part   atomic.Pointer[protocol.RemoteDisplay]
	looked time.Time

	errMu    sync.Mutex
	inputErr string
}

// New returns a service over opts.Backend.
func New(opts Options) *Service {
	if opts.Interval <= 0 {
		opts.Interval = defaultInterval
	}
	if opts.Enabled == nil {
		opts.Enabled = func() bool { return false }
	}
	if opts.SessionsEnabled == nil {
		opts.SessionsEnabled = func() bool { return false }
	}
	if opts.SessionIdle <= 0 {
		opts.SessionIdle = defaultSessionIdle
	}
	return &Service{opts: opts, streams: map[streamKey]*stream{}, controllers: map[string]*controlState{}, blocked: map[string]bool{}, controls: map[string]*controlSet{}}
}

// RequestGrant has the OS ask its user for a missing grant, or for every missing one when grant is empty.
func (s *Service) RequestGrant(grant string) error {
	switch grant {
	case "", protocol.RemoteDesktopGrantScreen, protocol.RemoteDesktopGrantInput:
	default:
		return fmt.Errorf("unknown grant %q", grant)
	}
	// The status that follows says why there is nothing to ask for.
	if ok, _ := s.opts.Backend.Supported(); !ok {
		return nil
	}
	return s.opts.Backend.RequestGrant(grant)
}

// Status reports whether remote desktop can run, the grants, the displays and the sessions.
func (s *Service) Status() protocol.RemoteDesktopStatus {
	ok, reason := s.opts.Backend.Supported()
	st := protocol.RemoteDesktopStatus{Supported: ok, Reason: reason, Enabled: s.opts.Enabled(), Sessions: s.Sessions()}
	st.Displays = s.displays()
	if !ok {
		st.ScreenPermission, st.InputPermission = protocol.RemoteDesktopPermDenied, protocol.RemoteDesktopPermDenied
		return st
	}
	st.ScreenPermission, st.InputPermission = s.opts.Backend.Permissions()
	return st
}

// Sessions lists the running streams and the sessions operating the computer, oldest first.
func (s *Service) Sessions() []protocol.RemoteDesktopSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.RemoteDesktopSession, 0, len(s.streams)+len(s.controllers))
	for _, st := range s.streams {
		out = append(out, protocol.RemoteDesktopSession{StreamID: st.key.id, ClientID: st.key.client, ClientName: st.owner.Name, DisplayID: st.display.ID, StartedAt: st.startedAt})
	}
	for id, a := range s.controllers {
		out = append(out, protocol.RemoteDesktopSession{SessionID: id, ClientName: a.name, StartedAt: a.startedAt})
	}
	slices.SortFunc(out, func(a, b protocol.RemoteDesktopSession) int { return a.StartedAt.Compare(b.StartedAt) })
	return out
}

// Admit says why a client cannot see this computer's screen now, or nil.
func (s *Service) Admit() error {
	if !s.opts.Enabled() {
		return ErrDisabled
	}
	if ok, reason := s.opts.Backend.Supported(); !ok {
		return errUnsupported(reason)
	}
	if screen, _ := s.opts.Backend.Permissions(); screen == protocol.RemoteDesktopPermDenied {
		return ErrNoScreenGrant
	}
	return nil
}

// Start begins streaming req's display to owner, replacing a stream of the same ID.
func (s *Service) Start(owner Owner, req protocol.RemoteDesktopStartRequest) (protocol.RemoteDesktopStartResponse, error) {
	if !s.opts.Enabled() {
		return protocol.RemoteDesktopStartResponse{}, ErrDisabled
	}
	display, err := s.admit(req.DisplayID)
	if err != nil {
		return protocol.RemoteDesktopStartResponse{}, err
	}
	var fitted FittedWindow
	giveBack := func() {}
	if req.FitWidth > 0 && req.FitHeight > 0 {
		s.fitMu.Lock()
		defer s.fitMu.Unlock()
		if fitted, err = s.fit(owner.ClientID, display, req.FitWidth, req.FitHeight); err != nil {
			return protocol.RemoteDesktopStartResponse{}, err
		}
		giveBack = fitted.Restore
	}
	first, display, err := s.capture(display)
	if err != nil {
		giveBack()
		return protocol.RemoteDesktopStartResponse{}, err
	}
	maxW, maxH := clampSide(req.MaxWidth), clampSide(req.MaxHeight)
	quality := req.Quality
	if quality <= 0 || quality > 100 {
		quality = defaultQuality
	}
	ctx, cancel := context.WithCancel(context.Background())
	st := &stream{
		key: streamKey{client: owner.ClientID, id: req.StreamID}, owner: owner, display: display, fitted: fitted,
		maxW: maxW, maxH: maxH, quality: quality, startedAt: time.Now(),
		acks: make(chan uint64, 8), inputs: make(chan protocol.RemoteDesktopInput, 256),
		cancel: cancel, done: make(chan struct{}),
	}
	st.look()
	first = cropTo(first, display, st.view())
	fw, fh := frameSize(first.Bounds().Dx(), first.Bounds().Dy(), maxW, maxH)
	s.mu.Lock()
	old := s.streams[st.key]
	s.streams[st.key] = st
	s.mu.Unlock()
	if old != nil {
		old.cancel()
		<-old.done
	}
	// The switch may have gone off before the stream was listed.
	if !s.opts.Enabled() {
		cancel()
		giveBack()
		close(st.done)
		s.takeIf(st)
		return protocol.RemoteDesktopStartResponse{}, ErrDisabled
	}
	go s.inputLoop(ctx, st)
	go s.run(ctx, st, first)
	s.notify()
	return protocol.RemoteDesktopStartResponse{StreamID: req.StreamID, Display: st.view(), FrameWidth: fw, FrameHeight: fh}, nil
}

func clampSide(v int) int {
	if v <= 0 || v > maxFrameSide {
		return maxFrameSide
	}
	return v
}

func pickDisplay(ds []protocol.RemoteDisplay, id int) (protocol.RemoteDisplay, bool) {
	for _, d := range ds {
		if d.ID == id {
			return d, true
		}
	}
	if id == 0 {
		for _, d := range ds {
			if d.Primary {
				return d, true
			}
		}
		if len(ds) > 0 {
			return ds[0], true
		}
	}
	return protocol.RemoteDisplay{}, false
}

// Stop ends one of a client's streams.
func (s *Service) Stop(clientID string, streamID uint32) error {
	st := s.take(streamKey{client: clientID, id: streamID})
	if st == nil {
		return ErrNoStream
	}
	st.cancel()
	<-st.done
	s.notify()
	return nil
}

// StopClient ends every stream of a client, when its socket closes.
func (s *Service) StopClient(clientID string) {
	s.stopWhere(func(st *stream) bool { return st.key.client == clientID }, "")
}

// StopStreams ends every stream, telling each client why, when the host turns remote desktop off; sessions operating the computer go on.
func (s *Service) StopStreams(reason string) {
	s.stopWhere(func(*stream) bool { return true }, reason)
}

// StopAll ends all control of the computer when the host's user disconnects everyone: every stream, telling each client why, and every session operating it, which stays shut out until computer use is turned off and on again.
func (s *Service) StopAll(reason string) {
	if s.endSessions(true) {
		s.notify()
	}
	s.stopWhere(func(*stream) bool { return true }, reason)
}

func (s *Service) stopWhere(match func(*stream) bool, reason string) {
	s.mu.Lock()
	var stopped []*stream
	for k, st := range s.streams {
		if match(st) {
			stopped = append(stopped, st)
			delete(s.streams, k)
		}
	}
	s.mu.Unlock()
	for _, st := range stopped {
		st.cancel()
		<-st.done
		if reason != "" {
			st.owner.Send(protocol.EncodeRemoteDesktopEnd(st.key.id, reason))
		}
	}
	if len(stopped) > 0 {
		s.notify()
	}
}

func (s *Service) take(k streamKey) *stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.streams[k]
	delete(s.streams, k)
	return st
}

func (s *Service) get(k streamKey) *stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[k]
}

func (s *Service) notify() {
	if s.opts.SessionsChanged != nil {
		s.opts.SessionsChanged(s.Sessions())
	}
}

// Ack records that a client received frame seq of its stream.
func (s *Service) Ack(clientID string, streamID uint32, seq uint64) {
	st := s.get(streamKey{client: clientID, id: streamID})
	if st == nil {
		return
	}
	select {
	case st.acks <- seq:
	default:
	}
}

// Input queues an input for a client's stream; inputs run in the order queued. Call it in the order the client sent them.
func (s *Service) Input(clientID string, in protocol.RemoteDesktopInput) error {
	st := s.get(streamKey{client: clientID, id: in.StreamID})
	if st == nil {
		return ErrNoStream
	}
	select {
	case st.inputs <- in:
		return nil
	default:
		return errors.New("remote desktop input is arriving faster than it can be applied")
	}
}

func (s *Service) inputLoop(ctx context.Context, st *stream) {
	var next *protocol.RemoteDesktopInput
	var held []protocol.RemoteDesktopInput
	defer func() {
		// The client is gone with buttons or keys down, and nobody else would let go of them.
		for _, in := range held {
			_ = s.apply(st.view(), in)
		}
	}()
	for {
		var in protocol.RemoteDesktopInput
		if next != nil {
			in, next = *next, nil
		} else {
			select {
			case <-ctx.Done():
				return
			case in = <-st.inputs:
			}
		}
		if st.display.IsDevice() {
			in, next = mergeScrolls(in, st.inputs)
		}
		if !s.opts.Enabled() {
			continue
		}
		if err := s.apply(st.view(), in); err != nil {
			st.errMu.Lock()
			st.inputErr = err.Error()
			st.errMu.Unlock()
		} else if !st.display.IsDevice() {
			held = releases(held, in)
		}
	}
}

// releases returns the inputs that let go of what a client still holds down after in; held are those from before it. An attached device needs none, since it is sent a touch only once that ends.
func releases(held []protocol.RemoteDesktopInput, in protocol.RemoteDesktopInput) []protocol.RemoteDesktopInput {
	switch in.Kind {
	case protocol.RemoteInputKey, protocol.RemoteInputText:
	default:
		// A button is released where the pointer is.
		for i := range held {
			held[i].X, held[i].Y = in.X, in.Y
		}
	}
	release := in
	switch {
	case in.Kind == protocol.RemoteInputDown, in.Kind == protocol.RemoteInputUp:
		release.Kind = protocol.RemoteInputUp
	case in.Kind == protocol.RemoteInputKey && (in.Down || in.Up):
		release.Down, release.Up = false, true
	default:
		return held
	}
	held = slices.DeleteFunc(held, func(h protocol.RemoteDesktopInput) bool {
		return h.Kind == release.Kind && buttonOf(h.Button) == buttonOf(release.Button) && h.Key == release.Key
	})
	if in.Kind == protocol.RemoteInputDown || in.Kind == protocol.RemoteInputKey && in.Down {
		held = append(held, release)
	}
	return held
}

// inputGranted checks that the OS lets this program control the computer.
func (s *Service) inputGranted() error {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	return s.inputGrantedLocked()
}

func (s *Service) inputGrantedLocked() error {
	if time.Since(s.grantedAt) > inputGrantTTL {
		if _, input := s.opts.Backend.Permissions(); input == protocol.RemoteDesktopPermDenied {
			return ErrNoInputGrant
		}
		s.grantedAt = time.Now()
	}
	return nil
}

// apply posts one input on display d.
func (s *Service) apply(d protocol.RemoteDisplay, in protocol.RemoteDesktopInput) error {
	if d.IsDevice() {
		if screen := s.device(d); screen != nil {
			return screen.Input(in)
		}
		return errDeviceGone
	}
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	b := s.opts.Backend
	if err := s.inputGrantedLocked(); err != nil {
		return err
	}
	x := d.X + int(clamp01(in.X)*float64(d.Width-1)+0.5)
	y := d.Y + int(clamp01(in.Y)*float64(d.Height-1)+0.5)
	switch in.Kind {
	case protocol.RemoteInputMove:
		return b.MoveTo(x, y, s.held)
	case protocol.RemoteInputDown:
		if err := b.MoveTo(x, y, s.held); err != nil {
			return err
		}
		s.held = buttonOf(in.Button)
		return b.Button(s.held, true)
	case protocol.RemoteInputUp:
		if err := b.MoveTo(x, y, s.held); err != nil {
			return err
		}
		s.held = ""
		return b.Button(buttonOf(in.Button), false)
	case protocol.RemoteInputClick:
		if err := b.MoveTo(x, y, ""); err != nil {
			return err
		}
		return b.Click(buttonOf(in.Button), max(in.Clicks, 1))
	case protocol.RemoteInputScroll:
		if err := b.MoveTo(x, y, s.held); err != nil {
			return err
		}
		return b.Scroll(in.DX, in.DY)
	case protocol.RemoteInputKey:
		if in.Key == "" {
			return errors.New("a key input without a key")
		}
		return b.Key(in.Key, in.Modifiers, in.Down, in.Up)
	case protocol.RemoteInputText:
		if in.Text == "" {
			return nil
		}
		return b.Type(in.Text)
	}
	return fmt.Errorf("unknown remote desktop input %q", in.Kind)
}

func buttonOf(b string) string {
	switch b {
	case protocol.RemoteButtonRight, protocol.RemoteButtonMiddle:
		return b
	}
	return protocol.RemoteButtonLeft
}

func clamp01(v float64) float64 { return min(max(v, 0), 1) }

// run captures and sends frames until ctx ends, the client stops acking, or capture fails.
func (s *Service) run(ctx context.Context, st *stream, first *image.RGBA) {
	defer close(st.done)
	if st.fitted != nil {
		defer st.fitted.Restore()
	}
	end := func(reason string) {
		if s.takeIf(st) {
			st.owner.Send(protocol.EncodeRemoteDesktopEnd(st.key.id, reason))
			s.notify()
		}
	}
	var prev, cur *image.RGBA
	var seq, acked uint64
	lastCX, lastCY := -2, -2
	capture := first
	next := time.Now()
	timer := time.NewTimer(0)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	defer timer.Stop()
	resetTimer := func(d time.Duration) {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(d)
	}
	for {
		// Wait for the client to take frames before sending more.
		for seq-acked >= window {
			resetTimer(stallTimeout)
			select {
			case <-ctx.Done():
				return
			case a := <-st.acks:
				acked = max(acked, min(a, seq))
			case <-timer.C:
				end("the viewer stopped answering")
				return
			}
		}
		if wait := time.Until(next); wait > 0 {
			resetTimer(wait)
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
		for drained := false; !drained; {
			select {
			case a := <-st.acks:
				acked = max(acked, min(a, seq))
			default:
				drained = true
			}
		}
		next = time.Now().Add(s.opts.Interval)
		if capture == nil {
			var err error
			st.look()
			if capture, _, err = s.capture(st.display); err != nil {
				end(err.Error())
				return
			}
			capture = cropTo(capture, st.display, st.view())
		}
		fw, fh := frameSize(capture.Bounds().Dx(), capture.Bounds().Dy(), st.maxW, st.maxH)
		var frame *image.RGBA
		zeroCopy := capture.Bounds() == image.Rect(0, 0, fw, fh) && capture.Stride == fw*4
		if zeroCopy {
			if prev != nil && (prev.Bounds().Dx() != fw || prev.Bounds().Dy() != fh) {
				prev = nil
			}
			frame = capture
		} else {
			if cur == nil || cur.Bounds().Dx() != fw || cur.Bounds().Dy() != fh {
				cur, prev = image.NewRGBA(image.Rect(0, 0, fw, fh)), nil
			}
			scaleInto(cur, capture)
			frame = cur
		}
		capture = nil
		cx, cy := s.cursorIn(st.view(), fw, fh)
		rects, key := changedRects(prev, frame)
		st.errMu.Lock()
		inputErr := st.inputErr
		st.inputErr = ""
		st.errMu.Unlock()
		if len(rects) == 0 && cx == lastCX && cy == lastCY && inputErr == "" {
			continue
		}
		header := protocol.RemoteDesktopFrameHeader{Seq: seq + 1, Width: fw, Height: fh, Key: key, CursorX: cx, CursorY: cy, InputError: inputErr}
		var jpegs [][]byte
		var err error
		header.Rects, jpegs, err = encodeRects(frame, rects, st.quality)
		if err != nil {
			end(err.Error())
			return
		}
		raw, err := protocol.EncodeRemoteDesktopFrame(st.key.id, header, jpegs)
		if err != nil {
			end(err.Error())
			return
		}
		if !st.owner.Send(raw) {
			if s.takeIf(st) {
				s.notify()
			}
			return
		}
		seq++
		lastCX, lastCY = cx, cy
		if zeroCopy {
			prev = frame
		} else {
			prev, cur = cur, prev
			if cur == nil {
				cur = image.NewRGBA(prev.Bounds())
			}
		}
	}
}

// cursorIn places the pointer in a frame of fw by fh showing display d, or -1, -1 off it.
func (s *Service) cursorIn(d protocol.RemoteDisplay, fw, fh int) (int, int) {
	if d.IsDevice() {
		return -1, -1
	}
	x, y := s.opts.Backend.Cursor()
	if x < d.X || y < d.Y || x >= d.X+d.Width || y >= d.Y+d.Height || d.Width <= 0 || d.Height <= 0 {
		return -1, -1
	}
	return (x - d.X) * fw / d.Width, (y - d.Y) * fh / d.Height
}
