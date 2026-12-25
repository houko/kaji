package design

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/design"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func list(ctx context.Context, cl *client.Client, cwd string) ([]string, error) {
	files, err := cl.ListFiles(ctx, cwd, "")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if f.IsDir && f.Path == "designs" {
			more, err := cl.ListFiles(ctx, cwd, f.Path)
			if err != nil {
				return nil, err
			}
			files = append(files, more...)
			break
		}
	}
	slices.SortStableFunc(files, func(a, b protocol.FileEntry) int { return b.ModTime.Compare(a.ModTime) })
	var paths []string
	for _, f := range files {
		if !f.IsDir && design.ValidPath(f.Path) {
			paths = append(paths, f.Path)
		}
	}
	return paths, nil
}

type gallery struct {
	paths         *core.Signal[[]string]
	html, problem *core.Signal[string]
	refresh       func()
	refreshing    *core.Signal[bool]
}

func observe(cx *core.Scope, app *state.AppState, draft *state.DesignDraft, cwd string) gallery {
	reload := core.NewSignal(cx, 0)
	busy := core.NewSignal(cx, false)
	g := gallery{refreshing: busy,
		paths: core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]),
		html:  core.NewSignal(cx, ""), problem: core.NewSignal(cx, ""),
		refresh: func() { busy.Set(true); reload.Set(reload.GetUntracked() + 1) },
	}
	status := core.NewMemo(cx, func() protocol.SessionStatus {
		if a := app.SelectedSession(); a != nil {
			return a.Status
		}
		return ""
	})
	var previous string
	var cancel context.CancelFunc
	stop := func() {
		if cancel != nil {
			cancel()
		}
	}
	cx.Cleanup(stop)
	cx.Effect(func() {
		reload.Get()
		status.Get()
		pending, source := draft.Pending.Get(), draft.Source.Get()
		stop()
		if source != previous {
			g.html.Set("")
			previous = source
		}
		cl := app.Client()
		if cl == nil {
			busy.Set(false)
			g.problem.Set(locales.DaemonNotConnected(cx))
			return
		}
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		go func() {
			request, done := context.WithTimeout(ctx, 15*time.Second)
			defer done()
			paths, err := list(request, cl, cwd)
			var file protocol.FileReadResponse
			if err == nil && source != "" && slices.Contains(paths, source) {
				file, err = cl.ReadFile(request, cwd, source)
			}
			cx.Post(func() {
				if ctx.Err() != nil || draft.Source.GetUntracked() != source || draft.Pending.GetUntracked() != pending {
					return
				}
				busy.Set(false)
				if err != nil {
					g.problem.Set(err.Error())
					return
				}
				g.paths.Set(paths)
				g.problem.Set("")
				if pending != "" && slices.Contains(paths, pending) {
					draft.ChangeSource(pending)
					return
				}
				if source != "" && (file.Binary || file.Content == "") {
					g.html.Set("")
					g.problem.Set(locales.DesignInvalid(cx))
					return
				}
				g.html.Set(file.Content)
			})
		}()
	})
	return g
}
