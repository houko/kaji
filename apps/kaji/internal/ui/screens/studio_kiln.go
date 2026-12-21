//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/kiln"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/modelview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// The workshop belongs to the office, so visiting another desk does not interrupt a build.
func studioKiln(cx *core.Scope, back func(), demo func() bool, brief func() string, prepare func(string)) func() core.Node {
	ctx := cx.Context()
	stage := core.NewSignal(cx, "")
	message := core.NewSignal(cx, "")
	var cancel context.CancelFunc
	var last kiln.Job
	var result kiln.Result
	var preview []byte
	var movie kiln.Movie
	cover := core.NewSignal(cx, false)
	failure := func(err error) {
		switch {
		case err == nil:
			message.Set("")
		case errors.Is(err, context.Canceled):
			message.Set(locales.KilnStop(cx))
		case errors.Is(err, context.DeadlineExceeded):
			message.Set(locales.KilnTimeout(cx))
		case errors.Is(err, kiln.ErrStageMissing):
			message.Set(locales.StageMissing(cx))
		case errors.Is(err, kiln.ErrMissing):
			message.Set(locales.KilnMissing(cx))
		case errors.Is(err, kiln.ErrInput):
			message.Set(locales.KilnInput(cx))
		default:
			message.Set(err.Error())
		}
	}
	build := func(job kiln.Job) {
		if stage.GetUntracked() != "" {
			return
		}
		home, err := os.UserHomeDir()
		if err != nil {
			failure(err)
			return
		}
		movie = kiln.Movie{}
		cover.Set(false)
		last = job
		op, stop := context.WithTimeout(ctx, 5*time.Minute)
		cancel = stop
		stage.Set("kiln")
		message.Set("")
		go func() {
			defer stop()
			next, e := kiln.Build(op, kiln.Binary(), filepath.Join(home, "Downloads", "Kaji-Kiln"), job, func(cmd string) {
				cx.Post(func() { stage.Set("kiln " + cmd) })
			})
			var data []byte
			if e == nil {
				data, e = os.ReadFile(next.Sheet)
			}
			cx.Post(func() { result = next; preview = data; failure(e); stage.Set("") })
		}()
	}
	render := func() {
		if stage.GetUntracked() != "" {
			return
		}
		model := result
		op, stop := context.WithTimeout(ctx, 5*time.Minute)
		cancel = stop
		message.Set("")
		stage.Set("NSGo Stage")
		go func() {
			defer stop()
			next, err := kiln.ExportMovie(op, kiln.StageBinary(), model, func(pct int) {
				cx.Post(func() { stage.Set(fmt.Sprintf("NSGo Stage   %d%%", pct)) })
			})
			cx.Post(func() {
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
		model := result.Model
		stage.Set("GLB")
		go func() {
			data, err := kiln.ReadModel(model)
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
			build(kiln.Job{Source: path})
		}
		return core.Dynamic(func(sc *core.Scope) core.Node {
			gold := func() core.Color { return core.RGB(0xffdc89) }
			pale := func() core.Color { return core.RGB(0xc8d9eb) }
			text := func(v string) core.Node { return ui.Text(v, 13, ui.Regular, pale) }
			title := func(v string) core.Node { return ui.Text(v, 15, ui.Semibold, gold) }
			row := func(nodes ...core.Node) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 7, AlignItems: core.AlignCenter}, Children: nodes}
			}
			action := func(id, name string, icon func() *core.SVG, f func()) core.Node {
				return motion.Action{TestID: "kiln-" + id, TextFunc: func() string { return name }, Icon: icon, Size: ui.SizeSmall, Variant: ui.ButtonOutline, OnPress: f}
			}
			top := []core.Node{action("back", locales.BrowserBack(cx), lucide.ArrowLeft, back)}
			var nodes []core.Node
			add := func(items ...core.Node) { nodes = append(nodes, items...) }
			if busy := stage.Get(); busy != "" {
				top = append(top, title(busy+" …"))
				if busy != "GLB" {
					top = append(top, action("cancel", locales.ActionCancel(cx), lucide.X, cancel))
				}
			} else {
				top = append(top, action("open-glb", locales.ModelOpen(cx), lucide.Box, func() {
					pick(core.PickFilesOptions{Title: locales.ModelOpen(cx), Types: []string{".glb"}}, open)
				}))
				if msg := message.Get(); msg != "" {
					add(text(msg))
				}
				if path := model.Get(); path != "" {
					top[0] = action("close-glb", locales.BrowserBack(cx), lucide.ArrowLeft, func() { model.Set("") })
					if path != result.Model && kiln.Binary() != "" {
						top = append(top, action("inspect", locales.KilnReady(cx), lucide.Image, func() {
							model.Set("")
							build(kiln.Job{Source: path})
						}))
					}
					add(title(filepath.Base(path)), core.View{Style: core.Style{Height: core.Pt(320)}, Children: []core.Node{
						modelview.View(sc, func(context.Context) ([]byte, error) { return kiln.ReadModel(path) }),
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
				} else if kiln.Binary() == "" {
					add(text(locales.KilnMissing(cx)))
				} else {
					add(title(locales.KilnLocal(cx)), row(
						action("arcade", locales.KilnArcade(cx), lucide.Box, func() { showTemplates.Set(false); build(kiln.Job{Template: "arcade"}) }),
						action("character", locales.KilnCharacter(cx), lucide.User, func() { showTemplates.Set(false); build(kiln.Job{Template: "character"}) }),
						action("scene", locales.KilnScene(cx), lucide.Boxes, func() { showTemplates.Set(false); build(kiln.Job{Template: "scene"}) })),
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
