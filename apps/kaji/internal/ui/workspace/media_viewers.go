package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"runtime"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/audio/stream"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
)

func init() {
	// Players choose a decoder by the type the stream names, and what a system knows of these differs.
	for ext, typ := range map[string]string{
		".mp4": "video/mp4", ".m4v": "video/x-m4v", ".mov": "video/quicktime", ".webm": "video/webm", ".mkv": "video/x-matroska", ".ogv": "video/ogg", ".3gp": "video/3gpp",
		".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".wav": "audio/wav", ".flac": "audio/flac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg", ".aif": "audio/aiff", ".aiff": "audio/aiff",
	} {
		_ = mime.AddExtensionType(ext, typ)
	}
}

// showsPDF reports whether the platform's web view shows a PDF by itself. Android's does not, and a browser's cannot reach the file.
func showsPDF(cx *core.Scope) bool {
	switch runtime.GOOS {
	case "darwin", "ios", "windows", "linux":
		return cx.Env().HasWebView()
	}
	return false
}

func mediaNotice(cx *core.Scope, icon func() *core.SVG, text func() string, more ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "media-notice",
		Role:   core.RoleStatus,
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10, Padding: core.All(24)},
		Children: append([]core.Node{
			theme.Icon(icon, 24, colors.Muted),
			theme.Textf(text, 13, ui.Regular, colors.Muted),
		}, more...),
	}
}

func mediaIcon(kind string) func() *core.SVG {
	switch kind {
	case state.MediaVideo:
		return lucide.FilePlay
	case state.MediaAudio:
		return lucide.FileMusic
	case state.MediaArchive:
		return lucide.FileArchive
	}
	return lucide.FileText
}

// editorMedia shows the active PDF, video, sound or archive. What it needs of the file comes from the host as it is needed, so a large file is never held whole.
func editorMedia(cx *core.Scope, app *state.AppState) core.Node {
	type source struct {
		client              *client.Client
		cwd, path, revision string
		size                int64
		offline             bool
	}
	file := core.NewMemo(cx, func() source {
		tab, ok := app.ActiveOpenFileTab()
		ws := app.SelectedWorkspace()
		if !ok || ws == nil {
			return source{}
		}
		return source{app.Client(), ws.Cwd, tab.Path, tab.Revision, tab.Size, !tab.OfflineAt.IsZero()}
	})
	attempt := core.NewSignal(cx, 0)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		src := file.Get()
		attempt.Get()
		if src.path == "" {
			return nil
		}
		kind := state.MediaKind(src.path)
		icon := mediaIcon(kind)
		if src.client == nil || src.offline {
			return mediaNotice(cx, icon, func() string { return locales.MediaUnavailable(cx) })
		}
		if kind == state.MediaPDF && !showsPDF(cx) || kind == state.MediaAudio && !cx.Env().CanPlayAudio() {
			return mediaNotice(cx, icon, func() string { return locales.MediaFailed(cx) })
		}
		f, err := state.OpenHostFile(src.client, src.cwd, src.path, src.size)
		if err != nil {
			return mediaNotice(cx, icon, func() string { return locales.MediaHostOutdated(cx) })
		}
		cx.Cleanup(f.Close)
		if kind == state.MediaArchive {
			return archiveList(cx, f)
		}
		in, err := stream.Open(context.Background(), stream.Source{Name: path.Base(src.path), OpenReader: func(ctx context.Context) (io.ReadSeekCloser, error) { return f.Reader(ctx), nil }})
		if err != nil {
			return mediaNotice(cx, icon, func() string { return locales.MediaFailed(cx) })
		}
		cx.Cleanup(in.Close)
		failed := core.NewSignal(cx, false)
		fail := func(error) { failed.Set(true) }
		return core.Show{
			When: failed.Get,
			Then: func(cx *core.Scope) core.Node {
				return mediaNotice(cx, icon, func() string { return locales.MediaFailed(cx) }, motion.Action{
					TestID:   "media-retry",
					Icon:     lucide.RotateCw,
					TextFunc: func() string { return locales.MediaRetry(cx) },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress:  func() { attempt.Update(func(n int) int { return n + 1 }) },
				})
			},
			Else: func(cx *core.Scope) core.Node {
				switch kind {
				case state.MediaVideo:
					return core.Video{
						TestID:       "media-video",
						Source:       in.Source.URI,
						Controls:     true,
						Paused:       true,
						ResizeMode:   core.Contain,
						AudioSession: core.AudioSessionPlayback,
						Label:        path.Base(src.path),
						OnError:      fail,
						Style:        core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
					}
				case state.MediaAudio:
					return soundPlayer(cx, path.Base(src.path), in.Source, fail)
				}
				return core.WebView{
					TestID:          "media-pdf",
					Source:          core.WebSrc(in.Source.URI),
					Incognito:       true,
					PinchZoom:       true,
					AllowNavigation: []string{"127.0.0.1"},
					Label:           path.Base(src.path),
					OnError:         fail,
					OnOpenWindow: func(req core.WebWindowRequest) {
						if req.UserInitiated {
							cx.OpenURL(req.URL, nil)
						}
					},
					Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				}
			},
		}
	})
}

// playerTime writes a position in a sound as 1:05, or 1:02:05 from an hour on.
func playerTime(d time.Duration) string {
	s := int(d / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// soundPlayer plays the sound at src once the user asks for it, with its position and length.
func soundPlayer(cx *core.Scope, name string, src audio.Source, fail func(error)) core.Node {
	colors := ui.ColorsOf(cx)
	playing := core.NewSignal(cx, false)
	at, length := core.NewSignal(cx, time.Duration(0)), core.NewSignal(cx, time.Duration(0))
	p := audio.NewPlayer(cx, src, audio.PlayerOptions{
		OnLoad: length.Set,
		OnProgress: func(position, duration time.Duration) {
			at.Set(position)
			length.Set(duration)
		},
		OnPause:      func(audio.PauseReason) { playing.Set(false) },
		OnEnd:        func() { playing.Set(false) },
		OnError:      fail,
		AudioSession: core.AudioSessionPlayback,
	})
	p.Preload()
	return core.View{
		TestID: "media-audio",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 16, Padding: core.All(24)},
		Children: []core.Node{
			theme.Icon(lucide.FileMusic, 32, colors.Muted),
			theme.Text(name, 14, ui.Medium, colors.Text),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Width: core.Pct(100), MaxWidth: core.Pt(460)},
				Children: []core.Node{
					motion.IconButton{
						TestID: "media-audio-play",
						Icon: func() *core.SVG {
							if playing.Get() {
								return lucide.Pause()
							}
							return lucide.Play()
						},
						Size: 34,
						LabelFunc: func() string {
							if playing.Get() {
								return locales.MediaPause(cx)
							}
							return locales.MediaPlay(cx)
						},
						OnPress: func() {
							if playing.GetUntracked() {
								p.Pause()
								playing.Set(false)
								return
							}
							playing.Set(true)
							p.Play(func(err error) {
								if err != nil {
									fail(err)
								}
							})
						},
					},
					theme.Textf(func() string { return playerTime(at.Get()) }, 12, ui.Regular, colors.Muted),
					ui.Slider{
						TestID:    "media-audio-seek",
						LabelFunc: func() string { return locales.MediaPosition(cx) },
						MaxFunc:   func() float64 { return length.Get().Seconds() },
						Disabled:  func() bool { return length.Get() == 0 },
						Value:     func() float64 { return at.Get().Seconds() },
						ValueText: func(v float64) string { return playerTime(time.Duration(v * float64(time.Second))) },
						OnChange: func(v float64) {
							to := time.Duration(v * float64(time.Second))
							p.Seek(to)
							at.Set(to)
						},
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					},
					theme.Textf(func() string { return playerTime(length.Get()) }, 12, ui.Regular, colors.Muted),
				},
			},
		},
	}
}

// archiveList shows what the zip archive f holds, without unpacking it.
func archiveList(cx *core.Scope, f *state.HostFile) core.Node {
	colors := ui.ColorsOf(cx)
	type listing struct {
		archive state.Archive
		err     error
		done    bool
	}
	list := core.NewSignalFunc(cx, listing{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cx.Cleanup(cancel)
	go func() {
		a, err := state.ListArchive(ctx, f)
		cx.Post(func() { list.Set(listing{a, err, true}) })
	}()
	return core.Dynamic(func(cx *core.Scope) core.Node {
		l := list.Get()
		switch {
		case !l.done:
			return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{ui.Spinner{}}}
		case errors.Is(l.err, state.ErrArchiveTooLong):
			return mediaNotice(cx, lucide.FileArchive, func() string { return locales.ArchiveTooLong(cx) })
		case l.err != nil:
			return mediaNotice(cx, lucide.FileArchive, func() string { return locales.ArchiveUnreadable(cx) })
		case len(l.archive.Entries) == 0:
			return mediaNotice(cx, lucide.FileArchive, func() string { return locales.ArchiveEmpty(cx) })
		}
		entries := l.archive.Entries
		return core.View{
			TestID: "media-archive",
			Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
			Children: []core.Node{
				core.View{
					Style:     core.Style{Padding: core.Symmetric(8, 16), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
					StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
					Children: []core.Node{
						theme.Textf(func() string {
							return locales.ArchiveSummary(cx, l.archive.Files, state.FormatBytes(l.archive.Size))
						}, 12, ui.Medium, colors.Muted),
					},
				},
				core.List{
					TestID:        "media-archive-list",
					Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Padding: core.Symmetric(6, 16)},
					Count:         func() int { return len(entries) },
					EstimatedSize: 28,
					Row: func(cx *core.Scope, row core.ListRow) core.Node {
						return core.Dynamic(func(cx *core.Scope) core.Node {
							i := row.Index()
							if i >= len(entries) {
								return nil
							}
							return archiveRow(colors, i, entries[i])
						})
					},
				},
			},
		}
	})
}

func archiveRow(colors ui.Colors, i int, e state.ArchiveEntry) core.Node {
	icon, size := lucide.File, state.FormatBytes(e.Size)
	if e.Dir {
		icon, size = lucide.Folder, ""
	}
	return core.View{
		TestID: "media-archive-row-" + strconv.Itoa(i),
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Height: core.Pt(28)},
		Children: []core.Node{
			theme.Icon(icon, 14, colors.Muted),
			core.Text{Content: e.Name, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
			theme.Text(size, 12, ui.Regular, colors.Muted),
		},
	}
}
