package state

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CanvasSession is the session whose canvas the open workspace shows: the selected session's, or its lead's, else the one of the session in the workspace that was last at work on its own (tracked). It is "" when there is none.
func (s *AppState) CanvasSession() string {
	if ag := s.SelectedSession(); ag != nil && ag.Labels[protocol.LabelCanvas] != "" {
		return ag.Labels[protocol.LabelCanvas]
	}
	ws := s.SelectedWorkspaceID.Get()
	var best protocol.SessionSnapshot
	for _, a := range s.Sessions.Get() {
		if a.WorkspaceID == ws && !a.Archived && a.Labels[protocol.LabelCanvas] == a.ID && (best.ID == "" || a.UpdatedAt.After(best.UpdatedAt)) {
			best = a
		}
	}
	return best.ID
}

// CanvasView is a canvas as one mounted view follows it. The daemon sends frames only while it is mounted.
type CanvasView struct {
	Picture CanvasPicture
	// Inked changes when the picture has more ink and Moved when a pointer moved, so each is drawn only when it must be.
	Inked, Moved *core.Signal[int]
	// Painters are the pointers on the canvas now, and Left counts those that were.
	Painters *core.Signal[[]protocol.CanvasWorker]
	Left     *core.Signal[int]
	// Ready is on once the picture is there, and Failed when it cannot be had.
	Ready, Failed *core.Signal[bool]
	// Wake is told that a frame arrived.
	Wake func()

	sessionID string
}

// NewCanvasView follows the canvas CanvasSession names for as long as cx lives, again after a reconnect.
func (s *AppState) NewCanvasView(cx *core.Scope) *CanvasView {
	v := &CanvasView{
		Inked:    core.NewSignal(cx, 0),
		Moved:    core.NewSignal(cx, 0),
		Painters: core.NewSignalFunc(cx, []protocol.CanvasWorker(nil), nil),
		Left:     core.NewSignal(cx, 0),
		Ready:    core.NewSignal(cx, false),
		Failed:   core.NewSignal(cx, false),
		Wake:     func() {},
	}
	s.canvasView = v
	session := core.NewMemo(cx, s.CanvasSession)
	var stop func()
	leave := func() {
		if stop != nil {
			stop()
			stop = nil
		}
	}
	cx.Effect(func() {
		id, up := session.Get(), s.ConnStatus.Get() == "connected"
		cx.Untrack(func() {
			leave()
			if id != v.sessionID {
				v.sessionID, v.Picture = id, CanvasPicture{}
				v.Ready.Set(false)
			}
			if cl := s.Client(); cl != nil && up && id != "" {
				stop = v.watch(cx, &s.canvasWatches, cl, id)
			}
		})
	})
	cx.Cleanup(func() {
		leave()
		if s.canvasView == v {
			s.canvasView = nil
		}
	})
	return v
}

// canvasWatches keeps the requests of views that come and go in order: a view that closes must not end the watch of one that just opened.
type canvasWatches struct {
	mu sync.Mutex // held during a request
	// views counts the views of each canvas.
	views sync.Map
}

func (w *canvasWatches) count(sessionID string) *atomic.Int32 {
	n, _ := w.views.LoadOrStore(sessionID, new(atomic.Int32))
	return n.(*atomic.Int32)
}

func (v *CanvasView) watch(cx *core.Scope, w *canvasWatches, cl *client.Client, sessionID string) (stop func()) {
	v.Failed.Set(false)
	n := w.count(sessionID)
	n.Add(1)
	go func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		ctx, end := context.WithTimeout(context.Background(), 15*time.Second)
		defer end()
		if err := cl.WatchCanvas(ctx, sessionID); err != nil {
			cx.Post(func() { v.Failed.Set(v.sessionID == sessionID && !v.Ready.GetUntracked()) })
		}
	}()
	return func() {
		n.Add(-1)
		go func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			if n.Load() > 0 {
				return
			}
			ctx, end := context.WithTimeout(context.Background(), 5*time.Second)
			defer end()
			_ = cl.UnwatchCanvas(ctx, sessionID)
		}()
	}
}

// applyCanvasFrame hands a pushed frame to the view that shows its canvas.
func (s *AppState) applyCanvasFrame(sm protocol.SessionMessage) {
	var ev protocol.CanvasFrameEvent
	if json.Unmarshal(sm.Data, &ev) != nil {
		return
	}
	now := time.Now()
	s.Scope.Post(func() {
		v := s.canvasView
		if v == nil || v.sessionID != ev.SessionID {
			return
		}
		v.Picture.Push(ev.Frame, now)
		if ev.Frame.Width > 0 {
			v.Ready.Set(true)
			v.Failed.Set(false)
			v.listPainters()
			v.Inked.Update(next)
			v.Moved.Update(next)
		}
		v.Wake()
	})
}

func next(n int) int { return n + 1 }

// Step moves the view on to now.
func (v *CanvasView) Step(now time.Time) {
	if v.Picture.Settled() {
		return
	}
	inked, joined := v.Picture.Step(now)
	if joined {
		v.listPainters()
	}
	if inked {
		v.Inked.Update(next)
	}
	v.Moved.Update(next)
}

func (v *CanvasView) listPainters() {
	var here []protocol.CanvasWorker
	for _, p := range v.Picture.Pointers {
		if !p.Gone {
			here = append(here, p.CanvasWorker)
		}
	}
	v.Painters.Set(here)
	v.Left.Set(len(v.Picture.Pointers) - len(here))
}
