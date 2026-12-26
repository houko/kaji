package design

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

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
	return extractDesignPaths(files), nil
}

// extractDesignPaths filters valid design files before sorting by ModTime so non-design entries are never sorted.
func extractDesignPaths(files []protocol.FileEntry) []string {
	var valid []protocol.FileEntry
	for _, f := range files {
		if !f.IsDir && design.ValidPath(f.Path) {
			if valid == nil {
				valid = make([]protocol.FileEntry, 0, min(len(files), 24))
			}
			valid = append(valid, f)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	slices.SortStableFunc(valid, func(a, b protocol.FileEntry) int { return b.ModTime.Compare(a.ModTime) })
	paths := make([]string, len(valid))
	for i, f := range valid {
		paths[i] = f.Path
	}
	return paths
}

// read returns the file, by download when it is more than the daemon returns as text: pictures inside a page soon are.
func read(ctx context.Context, cl *client.Client, cwd, source string) (protocol.FileReadResponse, error) {
	file, err := cl.ReadFile(ctx, cwd, source)
	if err != nil || !file.Binary || file.Size > protocol.MaxFileDownloadBytes {
		return file, err
	}
	data, err := cl.DownloadFile(ctx, cwd, source)
	if err == nil && utf8.Valid(data) {
		file.Content, file.Binary = string(data), false
	}
	return file, err
}

type gallery struct {
	size          *core.Signal[int64]
	stopped       *core.Signal[bool] // the session is done and Pending is not there
	paths         *core.Signal[[]string]
	html, problem *core.Signal[string]
	refresh       func()
	refreshing    *core.Signal[bool]
}

func observe(cx *core.Scope, app *state.AppState, draft *state.DesignDraft, cwd string) gallery {
	reload := core.NewSignal(cx, 0)
	busy := core.NewSignal(cx, false)
	g := gallery{refreshing: busy, size: core.NewSignal(cx, int64(0)), stopped: core.NewSignal(cx, false),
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
	over := core.NewMemo(cx, func() bool { return app.DesignStopped(draft.Pending.Get()) })
	var previous, loaded string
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
		ended := over.Get()
		if !ended {
			g.stopped.Set(false)
		}
		pending, source := draft.Pending.Get(), draft.Source.Get()
		stop()
		if source != previous {
			g.html.Set("")
			previous, loaded = source, ""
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
			request, done := context.WithTimeout(ctx, 30*time.Second)
			defer done()
			paths, err := list(request, cl, cwd)
			var file protocol.FileReadResponse
			if err == nil && source != "" && slices.Contains(paths, source) {
				file, err = read(request, cl, cwd, source)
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
				g.stopped.Set(ended)
				loaded = file.Revision
				g.size.Set(file.Size)
				switch {
				case source == "":
				case !slices.Contains(paths, source):
					g.problem.Set(locales.DesignMissing(cx))
				case file.Size > protocol.MaxFileDownloadBytes:
					g.problem.Set(locales.DesignTooLarge(cx, state.FormatBytes(protocol.MaxFileDownloadBytes)))
				case file.Binary || file.Content == "":
					g.problem.Set(locales.DesignInvalid(cx))
				}
				g.html.Set(file.Content)
			})
		}()
	})
	// The preview follows the files on disk, so a session's work shows while it still runs.
	var watches []func()
	unwatch := func() {
		for _, stop := range watches {
			stop()
		}
		watches = nil
	}
	cx.Cleanup(unwatch)
	cx.Effect(func() {
		cl, source, pending := app.Client(), draft.Source.Get(), draft.Pending.Get()
		unwatch()
		if cl == nil {
			return
		}
		again := func() { reload.Set(reload.GetUntracked() + 1) }
		if source != "" {
			watches = append(watches, app.WatchFile(cl, cwd, source, func(v protocol.FileVersion) {
				if v.Status != protocol.FileVersionError && v.Revision != loaded {
					again()
				}
			}))
		}
		if pending != "" {
			watches = append(watches, app.WatchFile(cl, cwd, pending, func(v protocol.FileVersion) {
				if v.Status == protocol.FileVersionReady && v.Size > 0 {
					again()
				}
			}))
		}
	})
	return g
}
