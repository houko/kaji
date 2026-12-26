package state

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/windowshot"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// How long the steps of a picture of the app's window take. All of them together stay below the 40 seconds the daemon waits.
const (
	// uiCaptureStill lets the notice of the picture before it leave the window.
	uiCaptureStill = 150 * time.Millisecond
	// uiCaptureArrive lets a view that was just shown load its content and end its transitions.
	uiCaptureArrive = 1500 * time.Millisecond
	uiCaptureStep   = 5 * time.Second
	// uiCaptureFrame bounds one of uiCaptureTries. macOS was seen to leave one unanswered while the screen was locked and the computer busy.
	uiCaptureFrame = 5 * time.Second
	uiCaptureTries = 2
	// uiCaptureQueue is how long a request waits for those before it.
	uiCaptureQueue = 8 * time.Second
)

// UICaptureState takes pictures of the app's own window for `kaji ui screenshot`. The window draws itself for them (Scope.Capture), which needs no Screen Recording permission and works while it is covered or hidden.
type UICaptureState struct {
	app *AppState
	// Taken is true from the moment a picture was taken until the next one begins. The shell tells the user of it.
	Taken *core.Signal[bool]
	mu    sync.Mutex // held for one picture
}

func newUICaptureState(s *AppState) *UICaptureState {
	return &UICaptureState{app: s, Taken: core.NewSignal(s.Scope, false)}
}

// register offers the window to the daemon of this computer. It may be called from a connection goroutine.
func (u *UICaptureState) register(host HostEntry, cl *client.Client) {
	if !host.IsLocal || !slices.Contains([]string{"darwin", "linux", "windows"}, runtime.GOOS) || !cl.ServerInfo().Features.UICapture {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info := core.App()
		_ = cl.RegisterUIHost(ctx, protocol.UIHostRegistration{PID: os.Getpid(), Name: cmp.Or(info.Name, "Kaji"), AppVersion: info.Version})
	}()
}

// handle answers a request over the connection it came from.
func (u *UICaptureState) handle(cl *client.Client, cmd protocol.UICaptureCommand) {
	asked := time.Now()
	u.mu.Lock()
	defer u.mu.Unlock()
	res := protocol.UICaptureResult{RequestID: cmd.RequestID}
	var err error
	if time.Since(asked) > uiCaptureQueue {
		err = errors.New("the Kaji desktop app is busy with other pictures, try again")
	} else {
		res.Capture, err = u.take(cmd.UICaptureRequest)
	}
	if err != nil {
		res.Capture, res.Error = nil, err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = cl.SendUICaptureResult(ctx, res)
}

// onUI runs fn on the UI goroutine and waits for it. An fn that did not start in time never runs.
func (u *UICaptureState) onUI(fn func()) error {
	const waiting, started, abandoned = 0, 1, 2
	var stage atomic.Int32
	done := make(chan struct{})
	u.app.Scope.Post(func() {
		if stage.CompareAndSwap(waiting, started) {
			defer close(done)
			fn()
		}
	})
	select {
	case <-done:
		return nil
	case <-time.After(uiCaptureStep):
		if stage.CompareAndSwap(waiting, abandoned) {
			return errors.New("the Kaji desktop app does not respond")
		}
		<-done
		return nil
	}
}

func (u *UICaptureState) take(req protocol.UICaptureRequest) (*protocol.UICapture, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	var back func()
	var showErr error
	if err := u.onUI(func() {
		u.Taken.Set(false)
		if req.View != "" {
			back, showErr = u.show(req.View)
		}
	}); err != nil {
		return nil, err
	}
	if showErr != nil {
		return nil, showErr
	}
	wait := uiCaptureStill
	if req.WaitMs > 0 {
		wait = max(wait, time.Duration(req.WaitMs)*time.Millisecond)
	} else if back != nil {
		wait = uiCaptureArrive
	}
	time.Sleep(wait)
	data, size, err := u.frame()
	if back != nil {
		// Nothing is lost when the app is too busy to go back at once: it does as soon as it can.
		u.app.Scope.Post(back)
	}
	if err != nil {
		return nil, err
	}
	var region *windowshot.Region
	if g := req.Region; g != nil {
		region = &windowshot.Region{X: g.X, Y: g.Y, Width: g.Width, Height: g.Height}
	}
	cut, err := windowshot.Cut(data, float64(size.Width), float64(size.Height), region, protocol.UICaptureMaxBytes)
	if err != nil {
		return nil, err
	}
	u.app.Scope.Post(func() { u.Taken.Set(true) })
	return &protocol.UICapture{
		View: req.View, PNG: cut.PNG, Width: cut.Width, Height: cut.Height, Scale: cut.Scale, Reduced: cut.Reduced,
		WindowWidth: float64(size.Width), WindowHeight: float64(size.Height),
	}, nil
}

// frame is the window as it is now, and its size in points.
func (u *UICaptureState) frame() ([]byte, core.Size, error) {
	for range uiCaptureTries - 1 {
		if png, size, err := u.frameOnce(); !errors.Is(err, errUICaptureSilent) {
			return png, size, err
		}
	}
	return u.frameOnce()
}

var errUICaptureSilent = errors.New("the Kaji desktop app returned no picture of its window")

func (u *UICaptureState) frameOnce() ([]byte, core.Size, error) {
	type answer struct {
		png  []byte
		size core.Size
		err  error
	}
	ch := make(chan answer, 1)
	u.app.Scope.Post(func() {
		size := core.Untracked(u.app.Scope, u.app.Scope.Env().Window)
		u.app.Scope.Capture(nil, func(png []byte, err error) { ch <- answer{png, size, err} })
	})
	select {
	case a := <-ch:
		if a.err != nil {
			return nil, core.Size{}, fmt.Errorf("the Kaji desktop app cannot take a picture of its window: %w", a.err)
		}
		return a.png, a.size, nil
	case <-time.After(uiCaptureFrame):
		return nil, core.Size{}, errUICaptureSilent
	}
}

// show turns the window to a view of protocol.UIViews and returns what goes back to where the user was, nil when the view shows already. Going back does nothing once the user has gone somewhere else.
func (u *UICaptureState) show(view string) (back func(), err error) {
	s := u.app
	if s.CompactLayout.GetUntracked() {
		return nil, errors.New("the Kaji window is too narrow to turn to a view, make it wider or leave out the view")
	}
	nav, section := NavSection(""), s.SettingsSection.GetUntracked()
	switch view {
	case protocol.UIViewHome:
		nav = NavHome
	case protocol.UIViewSessions:
		if s.SelectedWorkspaceID.GetUntracked() == "" {
			// The window would show Home instead.
			return nil, errors.New("no session is open in the Kaji window, so there is no sessions view to show")
		}
		nav = NavWorkspace
	case protocol.UIViewSwarm:
		nav = NavFleet
	case protocol.UIViewStatus:
		nav, section = NavSettings, SettingsHosts
	case protocol.UIViewStudio:
		nav = NavStudio
	case protocol.UIViewBots:
		if !s.Bots.Enabled() {
			return nil, errors.New("bots are switched off in Kaji's settings")
		}
		nav = NavBotHub
	case protocol.UIViewProjects:
		nav = NavProjects
	case protocol.UIViewAutomations:
		nav = NavAutomations
	case protocol.UIViewSettings:
		nav = NavSettings
	default:
		return nil, fmt.Errorf("this version of the Kaji desktop app has no view %q", view)
	}
	fromNav, fromSection := s.ActiveNav.GetUntracked(), s.SettingsSection.GetUntracked()
	if fromNav.Canonical() == nav && (view != protocol.UIViewStatus || fromSection == section) {
		return nil, nil
	}
	history := s.Shell.history
	history.entries = slices.Clone(history.entries)
	// Not OpenSetting, whose highlight would be in the picture. The computers come first in their section.
	s.SettingsSection.Set(section)
	s.ActiveNav.Set(nav)
	return func() {
		if s.ActiveNav.GetUntracked() != nav || s.SettingsSection.GetUntracked() != section {
			return
		}
		s.SettingsSection.Set(fromSection)
		s.ActiveNav.Set(fromNav)
		// The visit is not one of the user's, so Back must not lead to it. It is noted once this change is.
		s.Scope.Post(func() {
			if s.ActiveNav.GetUntracked() == fromNav && s.Shell.history.host == history.host {
				s.Shell.history = history
				s.Shell.updateHistoryButtons()
			}
		})
	}, nil
}
