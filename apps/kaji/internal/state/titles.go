package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// titleRegenerateTimeout leaves room for the daemon's five minute metadata generation deadline.
const titleRegenerateTimeout = 6 * time.Minute

// TitleRegeneration is a Regenerate title action on a session or a workspace (one ID is set) that waits for the user to confirm it replaces the title they chose.
type TitleRegeneration struct {
	SessionID   string
	WorkspaceID string
	Title       string
}

// TitlesState drives Regenerate title from the chat header and the sidebar row menu (Alma thread titles).
type TitlesState struct {
	app *AppState

	// Pending is the regeneration the confirm dialog asks about; the dialog is open while it is set.
	Pending *core.Signal[*TitleRegeneration]
	// running holds the sessions and workspaces whose title is being generated, keyed by titleKey.
	running *core.Signal[map[string]bool]
}

func newTitlesState(cx *core.Scope, app *AppState) *TitlesState {
	return &TitlesState{
		app:     app,
		Pending: core.NewSignal(cx, (*TitleRegeneration)(nil)),
		running: core.NewSignalFunc(cx, map[string]bool(nil), nil),
	}
}

func titleKey(r TitleRegeneration) string {
	if r.SessionID != "" {
		return "session:" + r.SessionID
	}
	return "workspace:" + r.WorkspaceID
}

// SessionRunning reports whether sessionID's title is being generated. Reactive.
func (t *TitlesState) SessionRunning(sessionID string) bool {
	return t.running.Get()[titleKey(TitleRegeneration{SessionID: sessionID})]
}

// WorkspaceRunning reports whether workspaceID's title is being generated. Reactive.
func (t *TitlesState) WorkspaceRunning(workspaceID string) bool {
	return t.running.Get()[titleKey(TitleRegeneration{WorkspaceID: workspaceID})]
}

// RegenerateSession regenerates a session's title, asking first when the user chose the current one.
func (t *TitlesState) RegenerateSession(sessionID string) {
	for _, a := range t.app.Sessions.GetUntracked() {
		if a.ID == sessionID {
			t.request(TitleRegeneration{SessionID: sessionID, Title: a.Title}, a.UserTitled())
			return
		}
	}
}

// RegenerateWorkspace regenerates a workspace's title, asking first when the user chose the current one. The branch keeps its name.
func (t *TitlesState) RegenerateWorkspace(workspaceID string) {
	for _, w := range t.app.Workspaces.GetUntracked() {
		if w.ID == workspaceID {
			t.request(TitleRegeneration{WorkspaceID: workspaceID, Title: w.Title}, w.UserTitled())
			return
		}
	}
}

func (t *TitlesState) request(r TitleRegeneration, userTitled bool) {
	if userTitled {
		t.Pending.Set(&r)
		return
	}
	t.run(r, false)
}

// Confirm replaces the user's title the confirm dialog asked about.
func (t *TitlesState) Confirm() {
	r := t.Pending.GetUntracked()
	t.Pending.Set(nil)
	if r != nil {
		t.run(*r, true)
	}
}

func (t *TitlesState) run(r TitleRegeneration, force bool) {
	cl := t.app.Client()
	key := titleKey(r)
	if cl == nil || t.running.GetUntracked()[key] {
		return
	}
	t.setRunning(key, true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), titleRegenerateTimeout)
		defer cancel()
		var (
			ag  protocol.SessionSnapshot
			ws  protocol.Workspace
			err error
		)
		if r.SessionID != "" {
			ag, err = cl.RegenerateSessionTitle(ctx, r.SessionID, force)
		} else {
			ws, err = cl.RegenerateWorkspaceTitle(ctx, r.WorkspaceID, force)
		}
		t.app.Scope.Post(func() {
			t.setRunning(key, false)
			switch {
			case err != nil:
				t.app.NotifyError(err.Error())
			case r.SessionID != "":
				t.app.upsertSession(ag)
			default:
				t.app.upsertWorkspace(ws)
			}
		})
	}()
}

func (t *TitlesState) setRunning(key string, on bool) {
	next := map[string]bool{}
	for k, v := range t.running.GetUntracked() {
		if k != key {
			next[k] = v
		}
	}
	if on {
		next[key] = true
	}
	t.running.Set(next)
}
