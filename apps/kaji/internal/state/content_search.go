package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// contentSearchDebounce is how long typing pauses before the search runs.
const contentSearchDebounce = 200 * time.Millisecond

// ContentSearchOptions are the content search toggles, remembered across launches.
type ContentSearchOptions struct {
	CaseSensitive bool `json:"caseSensitive,omitempty"`
	WholeWord     bool `json:"wholeWord,omitempty"`
	Regex         bool `json:"regex,omitempty"`
}

// ContentSearchState is the search-in-files dialog (T3 Code ProjectContentSearchDialog): the query and toggles, and the latest results for the selected workspace. Searches run on the host the workspace lives on, debounced, and a response that a newer query superseded is dropped.
type ContentSearchState struct {
	app *AppState

	Open      *core.Signal[bool]
	Query     *core.Signal[string]
	Options   *core.Persisted[ContentSearchOptions]
	Searching *core.Signal[bool]
	Result    *core.Signal[protocol.FileContentSearchResponse]
	Error     *core.Signal[string]

	seq    int
	timer  *time.Timer
	cancel context.CancelFunc
}

func newContentSearchState(cx *core.Scope, app *AppState) *ContentSearchState {
	cs := &ContentSearchState{
		app:       app,
		Open:      core.NewSignal(cx, false),
		Query:     core.NewSignal(cx, ""),
		Options:   core.NewPersisted(cx, "kaji.contentSearchOptions", ContentSearchOptions{}, core.PersistOptions{}),
		Searching: core.NewSignal(cx, false),
		Result:    core.NewSignalFunc(cx, protocol.FileContentSearchResponse{}, nil),
		Error:     core.NewSignal(cx, ""),
	}
	// Opening the dialog, or switching workspace while it is open, searches the workspace now on screen again.
	cx.Effect(func() {
		app.SelectedWorkspaceID.Get()
		if !cs.Open.Get() {
			return
		}
		cx.Untrack(func() { cs.schedule(0) })
	})
	cx.Cleanup(cs.stop)
	return cs
}

// SetQuery changes the query and searches once typing pauses.
func (cs *ContentSearchState) SetQuery(q string) {
	cs.Query.Set(q)
	cs.schedule(contentSearchDebounce)
}

// UpdateOptions changes the toggles and searches again at once.
func (cs *ContentSearchState) UpdateOptions(fn func(*ContentSearchOptions)) {
	_ = cs.Options.Update(func(o ContentSearchOptions) ContentSearchOptions {
		fn(&o)
		return o
	})
	cs.schedule(0)
}

func (cs *ContentSearchState) stop() {
	if cs.timer != nil {
		cs.timer.Stop()
	}
	if cs.cancel != nil {
		cs.cancel()
	}
}

// schedule replaces any pending or running search with one for the current query after delay.
func (cs *ContentSearchState) schedule(delay time.Duration) {
	cs.stop()
	cs.seq++
	mine := cs.seq
	q := cs.Query.GetUntracked()
	ws := core.Untracked(cs.app.Scope, cs.app.SelectedWorkspace)
	cl := cs.app.Client()
	if q == "" || ws == nil || cl == nil {
		cs.Searching.Set(false)
		cs.Error.Set("")
		cs.Result.Set(protocol.FileContentSearchResponse{})
		return
	}
	opts := core.Untracked(cs.app.Scope, cs.Options.Get)
	req := protocol.FileContentSearchRequest{
		WorkspaceID:   ws.ID,
		Cwd:           ws.Cwd,
		Query:         q,
		CaseSensitive: opts.CaseSensitive,
		WholeWord:     opts.WholeWord,
		Regex:         opts.Regex,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	cs.cancel = cancel
	cs.Searching.Set(true)
	cs.timer = time.AfterFunc(delay, func() {
		defer cancel()
		res, err := cl.SearchFileContents(ctx, req)
		cs.app.Scope.Post(func() {
			if mine != cs.seq {
				return
			}
			cs.Searching.Set(false)
			if err != nil {
				cs.Error.Set(err.Error())
				cs.Result.Set(protocol.FileContentSearchResponse{})
				return
			}
			cs.Error.Set("")
			cs.Result.Set(res)
		})
	})
}
