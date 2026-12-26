package state

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionFilesState lists the files a session wrote or edited, read from the host's record of its steps, so it needs no git repository.
type SessionFilesState struct {
	app *AppState

	// Session is the session whose files are listed; the list is open while it is set.
	Session *core.Signal[string]
	Loading *core.Signal[bool]
	Result  *core.Signal[protocol.SessionFilesResponse]
	Error   *core.Signal[string]
}

func newSessionFilesState(cx *core.Scope, app *AppState) *SessionFilesState {
	return &SessionFilesState{
		app:     app,
		Session: core.NewSignal(cx, ""),
		Loading: core.NewSignal(cx, false),
		Result:  core.NewSignalFunc(cx, protocol.SessionFilesResponse{}, nil),
		Error:   core.NewSignal(cx, ""),
	}
}

// Available reports whether the connected host can list a session's files. Reactive.
func (f *SessionFilesState) Available() bool {
	return f.app.ConnStatus.Get() == "connected" && f.app.ServerInfo.Get().Features.SessionFiles
}

// Open lists the files of sessionID.
func (f *SessionFilesState) Open(sessionID string) {
	cl := f.app.Client()
	if cl == nil || sessionID == "" {
		return
	}
	f.Session.Set(sessionID)
	f.Result.Set(protocol.SessionFilesResponse{})
	f.Error.Set("")
	f.Loading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.SessionFiles(ctx, sessionID)
		f.app.Scope.Post(func() {
			if f.Session.GetUntracked() != sessionID {
				return
			}
			f.Loading.Set(false)
			if err != nil {
				f.Error.Set(err.Error())
				return
			}
			f.Result.Set(res)
		})
	}()
}

// Close closes the list.
func (f *SessionFilesState) Close() { f.Session.Set("") }

// OpenFile closes the list and opens p, a path of it, in the Editor.
func (f *SessionFilesState) OpenFile(p string) {
	id := f.Session.GetUntracked()
	f.Close()
	for _, a := range f.app.Sessions.GetUntracked() {
		// A path in the session's folder is relative to it, and that can be a folder inside the workspace's.
		if a.ID == id && a.Cwd != "" && !path.IsAbs(p) && !strings.Contains(p, ":/") {
			p = path.Join(strings.ReplaceAll(a.Cwd, "\\", "/"), p)
		}
	}
	f.app.ActiveNav.Set(NavWorkspace)
	f.app.OpenFileLink(p)
}
