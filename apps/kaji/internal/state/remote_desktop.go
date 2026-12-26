package state

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Remote desktop view phases.
const (
	RemoteDesktopIdle     = ""
	RemoteDesktopStarting = "starting"
	RemoteDesktopLive     = "live"
	RemoteDesktopEnded    = "ended"
)

// How often and how long a grant asked for is looked for.
const (
	grantCheckInterval = 2 * time.Second
	grantWatchTime     = 2 * time.Minute
)

// RemoteTouch is what one finger does on a remote screen.
type RemoteTouch int

const (
	RemoteTouchScroll RemoteTouch = iota
	// RemoteTouchDrag holds the left button.
	RemoteTouchDrag
	// RemoteTouchPad moves the pointer from where it is, as on a trackpad.
	RemoteTouchPad
)

// RemoteDesktopState is this device's view of the active host's screen, and who controls the active host now.
type RemoteDesktopState struct {
	app *AppState

	// Open shows the remote desktop view over the app.
	Open *core.Signal[bool]
	// Status is the active host's remote desktop status, loaded as the view or settings open.
	Status    *core.Signal[*protocol.RemoteDesktopStatus]
	StatusErr *core.Signal[string]
	Phase     *core.Signal[string]
	// EndReason says why the last stream ended or could not start.
	EndReason *core.Signal[string]
	// DisplayID is the display the view shows.
	DisplayID *core.Signal[int]
	Frame     *core.Signal[core.ImageSource]
	// FrameSize is the frame's size in pixels; Cursor the pointer in them, negative when off the display.
	FrameSize *core.Signal[core.Size]
	Cursor    *core.Signal[core.Point]
	// InputError is the last input the host could not apply, as a missing Accessibility grant.
	InputError *core.Signal[string]
	// Fit shows the host's window in front alone, in the shape of ViewSize, rather than the whole display.
	Fit *core.Signal[bool]
	// Full leaves a phone's screen to the picture alone, with the bars around it hidden.
	Full *core.Signal[bool]
	// ViewSize is the room the view has for the picture.
	ViewSize *core.Signal[core.Size]
	// Touch is what one finger does.
	Touch *core.Signal[RemoteTouch]
	// trackpad has the user start with RemoteTouchPad, as they last chose.
	trackpad *core.Persisted[bool]
	// Resuming says that the stream broke off and the view connects again by itself, and Still is the last picture before that, until there is a new one.
	Resuming *core.Signal[bool]
	Still    *core.Signal[core.ImageSource]
	// Sessions are the clients controlling the active host now.
	Sessions *core.Signal[[]protocol.RemoteDesktopSession]

	// Video is not zero while the view shows a video session rather than frames, and another number for each session.
	Video         *core.Signal[int]
	VideoStats    *core.Signal[RemoteVideoStats]
	VideoDisplays *core.Signal[RemoteVideoDisplays]
	// Transfers are the file transfers of the video session under way, in the order they started.
	Transfers *core.Signal[[]RemoteTransfer]
	// Sharp has the host send fewer pictures rather than blurrier ones when the connection is slow; CanSharp says that the video session's host can.
	Sharp    *core.Persisted[bool]
	CanSharp *core.Signal[bool]
	// Saving has the host send fewer pictures at a lower bit rate, for a connection paid by volume; CanSave says that the video session's host can.
	Saving  *core.Persisted[bool]
	CanSave *core.Signal[bool]
	// Muted leaves the host's sound unplayed here; HasSound says that the video session has any.
	Muted    *core.Persisted[bool]
	HasSound *core.Signal[bool]
	// CanClip says that the clipboards are apart and copied between by hand, HostClip is what was copied last at the host, and ClipOffer offers it for a moment.
	CanClip   *core.Signal[bool]
	HostClip  *core.Signal[*RemoteClip]
	ClipOffer *core.Signal[bool]
	// Private asks the host to cover its own displays while this view is open, and PrivateState is what came of it. CanPrivate says that the video session's host takes the wish, though its system may have no cover.
	Private      *core.Signal[bool]
	PrivateState *core.Signal[RemotePrivacy]
	CanPrivate   *core.Signal[bool]
	// CancelTransfer stops one of them, nil without a video session.
	CancelTransfer func(id uint32)
	// SelectVideoDisplay shows another display in the video session, nil without one.
	SelectVideoDisplay func(id string)
	// Unlock is what the locked computer asks for before it shows its screen, nil while it asks nothing.
	Unlock *core.Signal[*RemoteUnlock]
	// unlockStill says no pictures have come since it asked.
	unlockStill bool
	// videoInput takes inputs while a video session is live.
	videoInput func(protocol.RemoteDesktopInput)
	// videoPicture returns a video session's last picture, nil without one.
	videoPicture func() *image.RGBA
	// streamHost is the host the last stream was started on.
	streamHost string
	resume     *remoteResume
	// giveClip puts content on the host's clipboard, clipSince is when the session began, and stopClipOffer ends ClipOffer early.
	giveClip      func(RemoteClip) error
	clipSince     time.Time
	stopClipOffer func() bool

	videoClient *client.Client
	// videoFailed is the connection whose last video session did not start.
	videoFailed *client.Client
	videoStream *client.RemoteDesktopVideo

	// statusAsked numbers the status questions, and statusShown is the one whose answer Status holds.
	statusAsked, statusShown int
	stopGrantWatch           func() bool

	stream *client.RemoteDesktopStream
	inputs chan protocol.RemoteDesktopInput
	cancel context.CancelFunc
}

func newRemoteDesktopState(cx *core.Scope, app *AppState) *RemoteDesktopState {
	return &RemoteDesktopState{
		app:        app,
		Open:       core.NewSignal(cx, false),
		Status:     core.NewSignal(cx, (*protocol.RemoteDesktopStatus)(nil)),
		StatusErr:  core.NewSignal(cx, ""),
		Phase:      core.NewSignal(cx, RemoteDesktopIdle),
		EndReason:  core.NewSignal(cx, ""),
		DisplayID:  core.NewSignal(cx, 0),
		Frame:      core.NewSignalFunc(cx, core.ImageSource{}, nil),
		FrameSize:  core.NewSignal(cx, core.Size{}),
		Cursor:     core.NewSignal(cx, core.Point{X: -1, Y: -1}),
		InputError: core.NewSignal(cx, ""),
		Fit:        core.NewSignal(cx, false),
		Full:       core.NewSignal(cx, false),
		ViewSize:   core.NewSignal(cx, core.Size{}),
		Touch:      core.NewSignal(cx, RemoteTouchScroll),
		trackpad:   core.NewPersisted(cx, "kaji.remoteDesktopTrackpad", false, core.PersistOptions{}),
		Resuming:   core.NewSignal(cx, false),
		Still:      core.NewSignalFunc(cx, core.ImageSource{}, nil),
		Sessions:   core.NewSignalFunc(cx, []protocol.RemoteDesktopSession(nil), nil),

		Video:         core.NewSignal(cx, 0),
		VideoStats:    core.NewSignal(cx, RemoteVideoStats{}),
		VideoDisplays: core.NewSignalFunc(cx, RemoteVideoDisplays{}, nil),
		Transfers:     core.NewSignalFunc(cx, []RemoteTransfer(nil), nil),
		Unlock:        core.NewSignal(cx, (*RemoteUnlock)(nil)),
		Sharp:         core.NewPersisted(cx, "kaji.remoteDesktopSharp", false, core.PersistOptions{}),
		CanSharp:      core.NewSignal(cx, false),
		Saving:        core.NewPersisted(cx, "kaji.remoteDesktopSaving", false, core.PersistOptions{}),
		CanSave:       core.NewSignal(cx, false),
		Muted:         core.NewPersisted(cx, "kaji.remoteDesktopMuted", false, core.PersistOptions{}),
		HasSound:      core.NewSignal(cx, false),
		CanClip:       core.NewSignal(cx, false),
		HostClip:      core.NewSignal(cx, (*RemoteClip)(nil)),
		ClipOffer:     core.NewSignal(cx, false),
		Private:       core.NewSignal(cx, false),
		PrivateState:  core.NewSignal(cx, RemoteVisible),
		CanPrivate:    core.NewSignal(cx, false),
	}
}

// Supported reports whether the active host's daemon has remote desktop.
func (r *RemoteDesktopState) Supported() bool {
	cl := r.app.Client()
	return cl != nil && cl.ServerInfo().Features.RemoteDesktop
}

// CanFit reports whether the active host can show the window in front in the shape of this screen. An attached device has no windows.
func (r *RemoteDesktopState) CanFit() bool {
	cl := r.app.Client()
	return cl != nil && cl.ServerInfo().Features.RemoteDesktopFit && !protocol.RemoteDisplay{ID: r.DisplayID.Get()}.IsDevice()
}

// SetFit shows the window in front in the shape of this screen, or the whole display again.
func (r *RemoteDesktopState) SetFit(on bool) {
	r.Fit.Set(on)
	r.Start()
}

// Refit gives the window the shape of this screen again, as after the phone was turned.
func (r *RemoteDesktopState) Refit() {
	if r.Fit.GetUntracked() && r.Phase.GetUntracked() == RemoteDesktopLive {
		r.Start()
	}
}

// RefreshStatus loads the active host's status.
func (r *RemoteDesktopState) RefreshStatus() {
	r.loadStatus(func(ctx context.Context, cl *client.Client) (protocol.RemoteDesktopStatus, error) {
		return cl.RemoteDesktopStatus(ctx)
	})
}

// RequestGrant has the active host's OS ask for a missing grant, protocol.RemoteDesktopGrantScreen or RemoteDesktopGrantInput, or for every one when grant is empty. What it asks shows on the host, whose user answers in System Settings, so the status is read again until the grant is there, grantWatchTime passes or StopWatchingGrants is called.
func (r *RemoteDesktopState) RequestGrant(grant string) {
	cl := r.app.Client()
	r.loadStatus(func(ctx context.Context, cl *client.Client) (protocol.RemoteDesktopStatus, error) {
		return cl.RequestRemoteDesktopPermissions(ctx, grant)
	})
	r.StopWatchingGrants()
	left := int(grantWatchTime / grantCheckInterval)
	var check func()
	check = func() {
		if left--; left < 0 || r.app.Client() != cl || !r.lacksGrant(grant) {
			return
		}
		r.RefreshStatus()
		r.stopGrantWatch = r.app.Scope.AfterFunc(grantCheckInterval, check)
	}
	r.stopGrantWatch = r.app.Scope.AfterFunc(grantCheckInterval, check)
}

// StopWatchingGrants ends the checks RequestGrant started, as the page that shows the grants closes.
func (r *RemoteDesktopState) StopWatchingGrants() {
	if r.stopGrantWatch != nil {
		r.stopGrantWatch()
		r.stopGrantWatch = nil
	}
}

func (r *RemoteDesktopState) lacksGrant(grant string) bool {
	s := r.Status.GetUntracked()
	if s == nil {
		return true
	}
	return grant != protocol.RemoteDesktopGrantInput && s.ScreenPermission == protocol.RemoteDesktopPermDenied ||
		grant != protocol.RemoteDesktopGrantScreen && s.InputPermission == protocol.RemoteDesktopPermDenied
}

func (r *RemoteDesktopState) loadStatus(read func(context.Context, *client.Client) (protocol.RemoteDesktopStatus, error)) {
	cl := r.app.Client()
	if cl == nil || !cl.ServerInfo().Features.RemoteDesktop {
		return
	}
	r.statusAsked++
	n := r.statusAsked
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		st, err := read(ctx, cl)
		r.app.Scope.Post(func() {
			// An answer that a later question has overtaken would show a grant as missing again.
			if r.app.Client() != cl || n < r.statusShown {
				return
			}
			r.statusShown = n
			if err != nil {
				r.StatusErr.Set(err.Error())
				return
			}
			r.StatusErr.Set("")
			r.Status.Set(&st)
			r.Sessions.Set(st.Sessions)
		})
	}()
}

// SetEnabled turns remote desktop on or off on the active host.
func (r *RemoteDesktopState) SetEnabled(on bool) {
	if r.app.Client() == nil {
		return
	}
	r.app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.RemoteDesktop = on }, func(saved protocol.DaemonConfig) {
		r.RefreshStatus()
		// Turned on from the view that said it was off: connect at once.
		if saved.RemoteDesktop && r.Open.GetUntracked() && r.Phase.GetUntracked() == RemoteDesktopEnded {
			r.Start()
		}
	})
}

// SetSessionsEnabled turns on or off whether sessions on the active host may operate it through the computer tools.
func (r *RemoteDesktopState) SetSessionsEnabled(on bool) {
	if r.app.Client() == nil {
		return
	}
	r.app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.SessionComputerUse = on }, func(protocol.DaemonConfig) { r.RefreshStatus() })
}

// Show opens the view and starts streaming the chosen display.
func (r *RemoteDesktopState) Show() {
	r.Open.Set(true)
	// The device shown last may be gone or attached to another computer.
	if r.ShowsDevice() {
		r.DisplayID.Set(0)
	}
	r.startTouch()
	r.videoFailed = nil
	r.Start()
}

// Close stops the stream and closes the view.
func (r *RemoteDesktopState) Close() {
	r.Fit.Set(false)
	r.Full.Set(false)
	r.Private.Set(false)
	r.Stop()
	r.Open.Set(false)
}

// Devices are the phones, tablets and emulators attached to the active host.
func (r *RemoteDesktopState) Devices() []protocol.RemoteDisplay {
	st := r.Status.Get()
	if st == nil {
		return nil
	}
	var out []protocol.RemoteDisplay
	for _, d := range st.Displays {
		if d.IsDevice() {
			out = append(out, d)
		}
	}
	return out
}

// ShowsDevice reports whether the view shows a device rather than a display of the host.
func (r *RemoteDesktopState) ShowsDevice() bool {
	return protocol.RemoteDisplay{ID: r.DisplayID.GetUntracked()}.IsDevice()
}

// ShowDisplay streams another display or device.
func (r *RemoteDesktopState) ShowDisplay(id int) {
	was := r.ShowsDevice()
	r.DisplayID.Set(id)
	if r.ShowsDevice() {
		r.Fit.Set(false)
	}
	if r.ShowsDevice() != was {
		r.startTouch()
	}
	r.Start()
}

// startTouch takes the mode a finger starts in: it drags on a device, as it does on the device itself, and is on a computer what the user last chose of a trackpad and a touch screen.
func (r *RemoteDesktopState) startTouch() {
	switch {
	case r.ShowsDevice():
		r.Touch.Set(RemoteTouchDrag)
	case r.trackpad.GetUntracked():
		r.Touch.Set(RemoteTouchPad)
	default:
		r.Touch.Set(RemoteTouchScroll)
	}
}

// SetTouch changes what one finger does.
func (r *RemoteDesktopState) SetTouch(t RemoteTouch) {
	r.Touch.Set(t)
	if !r.ShowsDevice() {
		_ = r.trackpad.Set(t == RemoteTouchPad)
	}
}

// Start starts streaming DisplayID of the active host, replacing a running stream.
func (r *RemoteDesktopState) Start() {
	r.endResume()
	r.start()
}

func (r *RemoteDesktopState) start() {
	r.stop()
	cl := r.app.Client()
	if cl == nil {
		r.fail(errors.New("not connected to a computer"))
		return
	}
	r.streamHost = r.app.ActiveHostID.GetUntracked()
	r.Phase.Set(RemoteDesktopStarting)
	r.EndReason.Set("")
	r.InputError.Set("")
	// A video session shows the host's own displays only, and each whole.
	single := r.resume != nil && r.resume.frames
	if !single && r.canVideo(cl) && !r.ShowsDevice() && !r.Fit.GetUntracked() {
		r.startVideo(cl)
		return
	}
	r.startFrames(cl)
}

// startFrames streams DisplayID as JPEG frames.
func (r *RemoteDesktopState) startFrames(cl *client.Client) {
	if r.Private.GetUntracked() {
		// Only a video session covers the displays.
		r.Private.Set(false)
		r.app.NotifyInfo(locales.RemoteDesktopVisibleAgain(r.app.Scope))
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	inputs := make(chan protocol.RemoteDesktopInput, 256)
	r.inputs = inputs
	req := protocol.RemoteDesktopStartRequest{DisplayID: r.DisplayID.GetUntracked(), MaxWidth: remoteFrameMaxSide, MaxHeight: remoteFrameMaxSide, Quality: 70}
	fit := r.Fit.GetUntracked()
	if fit {
		size := r.ViewSize.GetUntracked()
		req.FitWidth, req.FitHeight = int(size.Width), int(size.Height)
	}
	go func() {
		sctx, scancel := context.WithTimeout(ctx, 20*time.Second)
		stream, err := cl.StartRemoteDesktop(sctx, req)
		scancel()
		if err != nil {
			r.app.Scope.Post(func() {
				switch {
				case r.cancel == nil || ctx.Err() != nil:
				case fit:
					// The whole display is still there to see.
					r.app.NotifyError(err.Error())
					r.SetFit(false)
				default:
					r.cancel = nil
					r.fail(err)
				}
			})
			return
		}
		if ctx.Err() != nil {
			_ = stream.Stop(context.Background())
			return
		}
		r.app.Scope.Post(func() {
			if ctx.Err() != nil {
				return
			}
			r.stream = stream
			r.Phase.Set(RemoteDesktopLive)
		})
		go r.sendInputs(ctx, stream, inputs)
		r.readFrames(ctx, stream)
	}()
}

// remoteFrameMaxSide caps frames to a size phones decode and draw at the daemon's pace.
const remoteFrameMaxSide = 1920

func (r *RemoteDesktopState) fail(err error) { r.streamEnded(err.Error(), true) }

// Stop ends the running stream, if any.
func (r *RemoteDesktopState) Stop() {
	r.endResume()
	r.stop()
}

func (r *RemoteDesktopState) stop() {
	r.stopVideo()
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	if s := r.stream; s != nil {
		r.stream = nil
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.Stop(ctx)
		}()
	}
	r.inputs = nil
	if r.Phase.GetUntracked() != RemoteDesktopEnded {
		r.Phase.Set(RemoteDesktopIdle)
	}
}

// StopAll ends every client's control of the active host, from the host's own notice.
func (r *RemoteDesktopState) StopAll() {
	cl := r.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.StopAllRemoteDesktop(ctx); err != nil {
			r.app.Scope.Post(func() { r.app.NotifyError(err.Error()) })
		}
	}()
}

// Send queues an input; inputs go out in order, consecutive moves merged into the latest.
func (r *RemoteDesktopState) Send(in protocol.RemoteDesktopInput) {
	if r.videoInput != nil {
		r.videoInput(in)
		return
	}
	if r.inputs == nil {
		return
	}
	select {
	case r.inputs <- in:
	default:
	}
}

func (r *RemoteDesktopState) sendInputs(ctx context.Context, stream *client.RemoteDesktopStream, inputs chan protocol.RemoteDesktopInput) {
	var next *protocol.RemoteDesktopInput
	for {
		var in protocol.RemoteDesktopInput
		if next != nil {
			in, next = *next, nil
		} else {
			select {
			case <-ctx.Done():
				return
			case in = <-inputs:
			}
		}
		// While moves queue up behind a slow link, only the last one matters.
		for in.Kind == protocol.RemoteInputMove {
			select {
			case more := <-inputs:
				if more.Kind != protocol.RemoteInputMove {
					next = &more
					goto send
				}
				in = more
				continue
			default:
			}
			break
		}
	send:
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := stream.Input(wctx, in)
		cancel()
		if err != nil && ctx.Err() != nil {
			return
		}
	}
}

// readFrames applies frames to a picture and shows it, acking each once the UI took it. Two buffers take turns: the one being written is never the one the last commit showed.
func (r *RemoteDesktopState) readFrames(ctx context.Context, stream *client.RemoteDesktopStream) {
	var bufs [2]*image.RGBA
	var version uint64
	shown := make(chan struct{}, 1)
	for f := range stream.Frames() {
		if ctx.Err() != nil {
			return
		}
		w, h := f.Header.Width, f.Header.Height
		cur := bufs[version%2]
		prev := bufs[(version+1)%2]
		if cur == nil || cur.Bounds().Dx() != w || cur.Bounds().Dy() != h {
			cur = image.NewRGBA(image.Rect(0, 0, w, h))
			bufs[version%2] = cur
		}
		if !f.Header.Key && prev != nil && prev.Bounds() == cur.Bounds() {
			copy(cur.Pix, prev.Pix)
		}
		for i, rc := range f.Header.Rects {
			img, err := jpeg.Decode(bytes.NewReader(f.JPEGs[i]))
			if err != nil {
				continue
			}
			draw.Draw(cur, image.Rect(rc.X, rc.Y, rc.X+rc.W, rc.Y+rc.H), img, img.Bounds().Min, draw.Src)
		}
		version++
		src := core.ImageSource{Pixels: cur, Version: version, Size: core.Size{Width: core.Points(w), Height: core.Points(h)}}
		cursor := core.Point{X: core.Points(f.Header.CursorX), Y: core.Points(f.Header.CursorY)}
		inputErr := f.Header.InputError
		r.app.Scope.Post(func() {
			if ctx.Err() == nil {
				r.endResume()
				r.Frame.Set(src)
				r.FrameSize.Set(src.Size)
				r.Cursor.Set(cursor)
				if inputErr != "" {
					r.InputError.Set(inputErr)
				}
			}
			shown <- struct{}{}
		})
		select {
		case <-ctx.Done():
			return
		case <-shown:
		}
		_ = stream.Ack(ctx, f.Header.Seq)
	}
	reason := stream.Reason()
	r.app.Scope.Post(func() {
		if ctx.Err() != nil {
			return
		}
		r.stream = nil
		r.cancel = nil
		r.inputs = nil
		if lostStream(reason) {
			r.beginResume()
		}
		r.streamEnded(reason, false)
	})
}

// applySessionsEvent stores a remote_desktop.sessions push (runs on the UI goroutine).
func (r *RemoteDesktopState) applySessionsEvent(st protocol.RemoteDesktopStatus) {
	r.Sessions.Set(st.Sessions)
	if cur := r.Status.GetUntracked(); cur != nil {
		next := *cur
		next.Enabled, next.Sessions = st.Enabled, st.Sessions
		r.Status.Set(&next)
	}
}

// ControlledBy lists who controls the active host while this device is not the one doing it, for the host's notice; sessions operating it count even while this device views it.
func (r *RemoteDesktopState) ControlledBy() []protocol.RemoteDesktopSession {
	if r.Open.Get() && r.Phase.Get() == RemoteDesktopLive {
		var sessions []protocol.RemoteDesktopSession
		for _, s := range r.Sessions.Get() {
			if s.SessionID != "" {
				sessions = append(sessions, s)
			}
		}
		return sessions
	}
	return r.Sessions.Get()
}

// afterConnect resets what belongs to the previous host and loads the new one's sessions.
func (r *RemoteDesktopState) afterConnect(cl *client.Client) {
	r.app.Scope.Post(func() {
		r.Status.Set(nil)
		r.Sessions.Set(nil)
		if r.app.Client() == cl {
			r.RefreshStatus()
		}
	})
}
