//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/modelview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The workshop belongs to the office, so visiting another desk does not interrupt a build.
func studioKiln(cx *core.Scope, app *state.AppState, back func(), demo func() bool, brief func() string, prepare func(string)) func() core.Node {
	ctx := cx.Context()
	stage := core.NewSignal(cx, "")
	message := core.NewSignal(cx, "")
	kilnAvailable := core.NewSignal(cx, false)
	var cancel context.CancelFunc
	var activeJobID string
	var last protocol.KilnBuildRequest
	var result protocol.KilnBuildResponse
	var preview []byte
	var movie protocol.KilnExportMovieResponse
	cover := core.NewSignal(cx, false)

	if app != nil {
		unsub := app.SubscribeKilnProgress(func(ev protocol.KilnProgressEvent) {
			cx.Post(func() {
				if activeJobID == "" || ev.JobID != activeJobID {
					return
				}
				switch ev.Kind {
				case "build":
					if ev.Stage != "" {
						stage.Set("kiln " + ev.Stage)
					}
				case "movie":
					stage.Set(fmt.Sprintf("NSGo Stage   %d%%", ev.Percent))
				}
			})
		})
		cx.Cleanup(unsub)

		// A connection changes in several steps and each one asks again, so an answer that a newer question overtook must not count.
		asked := 0
		refreshStatus := func() {
			asked++
			question := asked
			cl := app.Client()
			if cl == nil || !cl.ServerInfo().Features.Kiln {
				kilnAvailable.Set(false)
				return
			}
			go func() {
				op, stop := context.WithTimeout(ctx, 5*time.Second)
				defer stop()
				st, err := cl.KilnStatus(op)
				if err != nil {
					return
				}
				cx.Post(func() {
					if app.Client() == cl && question == asked {
						kilnAvailable.Set(st.KilnAvailable)
					}
				})
			}()
		}
		cx.Effect(func() {
			_ = app.ConnGen.Get()
			connected := app.ConnStatus.Get() == "connected"
			supported := app.ServerInfo.Get().Features.Kiln
			if !connected || !supported {
				kilnAvailable.Set(false)
				return
			}
			cx.Untrack(refreshStatus)
		})
	}

	failure := func(err error) {
		if err == nil {
			message.Set("")
			return
		}
		var ke *protocol.KilnError
		if errors.As(err, &ke) {
			switch ke.Code {
			case protocol.KilnErrCanceled:
				message.Set(locales.KilnStop(cx))
				return
			case protocol.KilnErrTimeout:
				message.Set(locales.KilnTimeout(cx))
				return
			case protocol.KilnErrStageMissing:
				message.Set(locales.StageMissing(cx))
				return
			case protocol.KilnErrMissing:
				message.Set(locales.KilnMissing(cx))
				return
			case protocol.KilnErrInput:
				message.Set(locales.KilnInput(cx))
				return
			case protocol.KilnErrModelTooLarge:
				message.Set(locales.ModelTooLarge(cx))
				return
			}
		}
		switch {
		case errors.Is(err, context.Canceled):
			message.Set(locales.KilnStop(cx))
		case errors.Is(err, context.DeadlineExceeded):
			message.Set(locales.KilnTimeout(cx))
		case errors.Is(err, protocol.ErrKilnModelTooLarge):
			message.Set(locales.ModelTooLarge(cx))
		default:
			message.Set(err.Error())
		}
	}

	cancelActive := func() {
		jobID := activeJobID
		if cancel != nil {
			cancel()
		}
		if jobID != "" && app != nil {
			if cl := app.Client(); cl != nil {
				go func() {
					op, stop := context.WithTimeout(context.Background(), 5*time.Second)
					defer stop()
					_, _ = cl.KilnCancel(op, jobID)
				}()
			}
		}
	}

	build := func(job protocol.KilnBuildRequest) {
		if stage.GetUntracked() != "" {
			return
		}
		if app == nil || app.Client() == nil {
			message.Set(locales.DaemonNotConnected(cx))
			return
		}
		cl := app.Client()
		if !cl.ServerInfo().Features.Kiln {
			message.Set(locales.DaemonFeatureUnavailable(cx))
			return
		}
		movie = protocol.KilnExportMovieResponse{}
		cover.Set(false)
		job.JobID = "kiln-" + uuid.NewString()[:8]
		last = protocol.KilnBuildRequest{Template: job.Template, Source: job.Source}
		activeJobID = job.JobID
		op, stop := context.WithTimeout(ctx, 5*time.Minute)
		cancel = stop
		stage.Set("kiln")
		message.Set("")
		go func() {
			defer stop()
			next, e := cl.KilnBuild(op, job)
			cx.Post(func() {
				if activeJobID == job.JobID {
					activeJobID = ""
				}
				if e == nil {
					result = next
					preview = next.SheetData
				}
				failure(e)
				stage.Set("")
			})
		}()
	}

	render := func() {
		if stage.GetUntracked() != "" {
			return
		}
		if app == nil || app.Client() == nil {
			message.Set(locales.DaemonNotConnected(cx))
			return
		}
		cl := app.Client()
		if !cl.ServerInfo().Features.Kiln {
			message.Set(locales.DaemonFeatureUnavailable(cx))
			return
		}
		jobID := "stage-" + uuid.NewString()[:8]
		req := protocol.KilnExportMovieRequest{JobID: jobID, Dir: result.Dir, Model: result.Model}
		activeJobID = jobID
		op, stop := context.WithTimeout(ctx, 5*time.Minute)
		cancel = stop
		message.Set("")
		stage.Set("NSGo Stage")
		go func() {
			defer stop()
			next, err := cl.KilnExportMovie(op, req)
			cx.Post(func() {
				if activeJobID == jobID {
					activeJobID = ""
				}
				if err == nil {
					movie = next
					cover.Set(true)
				}
				failure(err)
				stage.Set("")
			})
		}()
	}

	pick := func(opts core.PickFilesOptions, open func(string)) {
		cx.PickFiles(opts, func(chosen []core.File, err error) {
			if err != nil {
				failure(err)
				return
			}
			if len(chosen) == 1 {
				open(chosen[0].Path)
			}
		})
	}

	save := func() {
		if stage.GetUntracked() != "" {
			return
		}
		if app == nil || app.Client() == nil {
			message.Set(locales.DaemonNotConnected(cx))
			return
		}
		cl := app.Client()
		if !cl.ServerInfo().Features.Kiln {
			message.Set(locales.DaemonFeatureUnavailable(cx))
			return
		}
		model := result.Model
		stage.Set("GLB")
		go func() {
			op, stop := context.WithTimeout(ctx, 90*time.Second)
			defer stop()
			data, err := cl.KilnReadModel(op, model)
			cx.Post(func() {
				stage.Set("")
				if err != nil {
					failure(err)
					return
				}
				cx.SaveFile(core.SaveOptions{Name: filepath.Base(model), MIME: "model/gltf-binary", Data: data}, func(ok bool, _ string, e error) {
					if e != nil {
						failure(e)
					} else if ok {
						message.Set(locales.KilnSaved(cx))
					}
				})
			})
		}()
	}

	return func() core.Node {
		input := core.NewSignal(cx, brief())
		showTemplates := core.NewSignal(cx, false)
		model := core.NewSignal(cx, "")
		open := func(path string) {
			message.Set("")
			showTemplates.Set(false)
			if strings.EqualFold(filepath.Ext(path), ".glb") {
				model.Set(path)
				return
			}
			build(protocol.KilnBuildRequest{Source: path})
		}
		return core.Dynamic(func(sc *core.Scope) core.Node {
			gold := func() core.Color { return core.RGB(0xffdc89) }
			pale := func() core.Color { return core.RGB(0xc8d9eb) }
			text := func(v string) core.Node { return theme.Text(v, 13, ui.Regular, pale) }
			title := func(v string) core.Node { return theme.Text(v, 15, ui.Semibold, gold) }
			row := func(nodes ...core.Node) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 7, AlignItems: core.AlignCenter}, Children: nodes}
			}
			action := func(id, name string, icon func() *core.SVG, f func()) core.Node {
				return motion.Action{TestID: "kiln-" + id, TextFunc: func() string { return name }, Icon: icon, Size: ui.SizeSmall, Variant: ui.ButtonOutline, OnPress: f}
			}
			top := []core.Node{action("back", locales.BrowserBack(cx), lucide.ArrowLeft, back)}
			var nodes []core.Node
			add := func(items ...core.Node) { nodes = append(nodes, items...) }
			unsupported := app != nil && app.ConnStatus.Get() == "connected" && !app.ServerInfo.Get().Features.Kiln
			if busy := stage.Get(); busy != "" {
				top = append(top, title(busy+" …"))
				if busy != "GLB" {
					top = append(top, action("cancel", locales.ActionCancel(cx), lucide.X, cancelActive))
				}
			} else {
				if !unsupported {
					top = append(top, action("open-glb", locales.ModelOpen(cx), lucide.Box, func() {
						pick(core.PickFilesOptions{Title: locales.ModelOpen(cx), Types: []string{".glb"}}, open)
					}))
				}
				if msg := message.Get(); msg != "" {
					add(text(msg))
				}
				if path := model.Get(); path != "" {
					top[0] = action("close-glb", locales.BrowserBack(cx), lucide.ArrowLeft, func() { model.Set("") })
					if path != result.Model && kilnAvailable.Get() {
						top = append(top, action("inspect", locales.KilnReady(cx), lucide.Image, func() {
							model.Set("")
							build(protocol.KilnBuildRequest{Source: path})
						}))
					}
					add(title(filepath.Base(path)), core.View{Style: core.Style{Height: core.Pt(320)}, Children: []core.Node{
						modelview.View(sc, func(op context.Context) ([]byte, error) {
							if app == nil {
								return nil, errors.New(locales.DaemonNotConnected(cx))
							}
							cl := app.WaitClient(3 * time.Second)
							if cl == nil {
								return nil, errors.New(locales.DaemonNotConnected(cx))
							}
							if !cl.ServerInfo().Features.Kiln {
								return nil, errors.New(locales.DaemonFeatureUnavailable(cx))
							}
							return cl.KilnReadModel(op, path)
						}),
					}})
					return core.View{Style: core.Style{Gap: 12}, Children: append([]core.Node{row(top...)}, nodes...)}
				}
				if len(preview) > 0 {
					label, data := locales.KilnReady(cx), preview
					if cover.Get() && movie.Path != "" {
						label, data = locales.StageReady(cx), movie.Cover
					}
					add(title(label), core.Image{TestID: "kiln-preview", Source: core.ImageSource{Data: data}, ResizeMode: core.Contain, Style: core.Style{Width: core.Pct(100), Height: core.Pt(265), CornerRadius: 10}},
						text(fmt.Sprintf("%d %s    ·    %d %s    ·    %d %s", result.Asset.Triangles, locales.KilnTriangle(cx), result.Asset.Materials, locales.KilnMaterial(cx), result.Asset.DrawCalls, locales.KilnDraw(cx))))
				}
				var actions []core.Node
				reveal := func(path string) {
					cx.RevealFile(path, func(e error) {
						if e != nil {
							failure(e)
						}
					})
				}
				if result.Dir != "" {
					actions = append(actions, action("output", locales.KilnOutput(cx), lucide.Image, func() {
						path := result.Sheet
						if path == "" {
							path = result.Dir
						}
						reveal(path)
					}))
					if result.Source != "" {
						actions = append(actions, action("source", locales.KilnSource(cx), lucide.FileBox, func() { reveal(result.Source) }))
					}
					if len(preview) > 0 && strings.EqualFold(filepath.Ext(result.Model), ".glb") {
						actions = append(actions, action("view-glb", locales.ModelView(cx), lucide.Box, func() { open(result.Model) }), action("save", locales.KilnExport(cx), lucide.Download, save))
					}
					if last.Source != "" {
						actions = append(actions, action("again", locales.KilnAgain(cx), lucide.RefreshCw, func() { build(last) }))
					}
					add(row(actions...))
					if len(preview) > 0 && strings.EqualFold(filepath.Ext(result.Model), ".glb") {
						if movie.Path == "" {
							add(row(action("stage", locales.StageExport(cx), lucide.Clapperboard, render), text("720p   ·   30 fps   ·   4 s")))
						} else {
							toggle := locales.StageCover(cx)
							if cover.Get() {
								toggle = locales.KilnReady(cx)
							}
							add(row(action("movie", locales.StageReveal(cx), lucide.Film, func() { reveal(movie.Path) }), action("toggle", toggle, lucide.Image, func() { cover.Set(!cover.GetUntracked()) })))
						}
					}
				}
				if len(preview) > 0 && !showTemplates.Get() {
					top = append(top, action("templates", locales.KilnNew(cx), lucide.Plus, func() { showTemplates.Set(true) }))
				} else if unsupported {
					add(core.View{TestID: "kiln-unsupported", Children: []core.Node{text(locales.DaemonFeatureUnavailable(cx))}})
				} else if !kilnAvailable.Get() {
					add(text(locales.KilnMissing(cx)))
				} else {
					add(title(locales.KilnLocal(cx)), row(
						action("arcade", locales.KilnArcade(cx), lucide.Box, func() { showTemplates.Set(false); build(protocol.KilnBuildRequest{Template: "arcade"}) }),
						action("character", locales.KilnCharacter(cx), lucide.User, func() { showTemplates.Set(false); build(protocol.KilnBuildRequest{Template: "character"}) }),
						action("scene", locales.KilnScene(cx), lucide.Boxes, func() { showTemplates.Set(false); build(protocol.KilnBuildRequest{Template: "scene"}) })),
						action("pick", locales.KilnPick(cx), lucide.FolderOpen, func() {
							pick(core.PickFilesOptions{Title: locales.KilnPick(cx), Types: []string{".yaml", ".glb", ".gltf", ".obj", ".stl"}}, open)
						}), text(locales.KilnPickHint(cx)))
				}
				add(motion.Input{TestID: "kiln-brief", Multiline: true, PlaceholderFunc: func() string { return locales.KilnBrief(cx) }, LabelFunc: func() string { return locales.KilnBrief(cx) }, Value: input.Get, OnChange: input.Set},
					motion.Action{TestID: "kiln-prepare", Icon: lucide.Pencil, Size: ui.SizeSmall, TextFunc: func() string { return locales.KilnPrepare(cx) }, Disabled: func() bool { return strings.TrimSpace(input.Get()) == "" }, OnPress: func() { prepare(strings.TrimSpace(input.GetUntracked())) }})
				if demo() {
					add(text(locales.KilnDemo(cx)))
				}
			}
			return core.View{Style: core.Style{Gap: 12}, Children: append([]core.Node{row(top...)}, nodes...)}
		})
	}
}
