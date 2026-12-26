package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RewindPreviewState tells what going back to a message would do to the files, before the user chooses. A host that cannot tell, such as one with an older daemon, leaves Result nil, and every way to go back stays open.
type RewindPreviewState struct {
	app    *AppState
	asked  int
	Result *core.Signal[*protocol.RewindPreview]
}

func newRewindPreviewState(cx *core.Scope, app *AppState) *RewindPreviewState {
	return &RewindPreviewState{app: app, Result: core.NewSignal[*protocol.RewindPreview](cx, nil)}
}

// Load asks the host about the message row, which replaces what is known about another one.
func (r *RewindPreviewState) Load(row protocol.TimelineRow) {
	r.asked++
	asked := r.asked
	r.Result.Set(nil)
	cl := r.app.Client()
	if cl == nil || row.SessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.RewindPreview(ctx, row.SessionID, row.Sequence)
		if err != nil {
			return
		}
		r.app.Scope.Post(func() {
			if r.asked == asked {
				r.Result.Set(&res)
			}
		})
	}()
}

// FilesStay reports whether the files cannot go back to the message. Reactive.
func (r *RewindPreviewState) FilesStay() bool {
	p := r.Result.Get()
	return p != nil && p.Unavailable != ""
}

// Mode is chosen, or "conversation" when the files cannot go back. Reactive.
func (r *RewindPreviewState) Mode(chosen string) string {
	if r.FilesStay() {
		return "conversation"
	}
	return chosen
}
