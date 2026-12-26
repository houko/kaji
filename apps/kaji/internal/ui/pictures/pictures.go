// Package pictures shows pictures large: the viewer that covers the app, and the stage a picture file has in the editor. The pointer, the fingers and the keyboard zoom, move and change them.
package pictures

import (
	"bytes"
	"cmp"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

const (
	// maxEdge is the longest side a picture is laid out at. A larger one is drawn smaller, as no screen shows more and a phone's memory holds little more.
	maxEdge = 4096
	// maxZoom is how far a picture grows past its own size, enough to tell its pixels apart.
	maxZoom = 8
	// doneFor is how long a button shows its check after it did its work.
	doneFor = 1600 * time.Millisecond
	// barRoom is what the zoom bar takes under a picture.
	barRoom core.Points = 48
)

// unmeasured is the room of a picture whose size only the platform can read, until it has loaded.
var unmeasured = core.Size{Width: 1024, Height: 768}

// content is a picture as far as it is read, or what draws itself.
type content struct {
	data   []byte
	draw   func(cx *core.Scope) core.Node
	size   core.Size
	failed bool
}

func (c content) ready() bool { return len(c.data) > 0 || c.draw != nil }

// read reads p for as long as cx lives.
func read(cx *core.Scope, app *state.AppState, p state.Picture) *core.Signal[content] {
	out := core.NewSignalFunc(cx, content{}, nil)
	if p.Draw != nil {
		out.Set(content{draw: p.Draw})
		return out
	}
	if len(p.Data) > 0 {
		out.Set(contentOf(p.Data))
		return out
	}
	ctx := cx.Context()
	go func() {
		c := content{failed: true}
		if data, err := app.ReadPicture(ctx, p); err == nil && len(data) > 0 {
			c = contentOf(data)
		}
		cx.Post(func() { out.Set(c) })
	}()
	return out
}

func contentOf(data []byte) content {
	c := content{data: data, size: unmeasured}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		c.size = laidOut(core.Size{Width: core.Points(cfg.Width), Height: core.Points(cfg.Height)})
	}
	return c
}

// laidOut is the size a picture of this many pixels is laid out at.
func laidOut(pixels core.Size) core.Size {
	if pixels.Width <= 0 || pixels.Height <= 0 {
		return unmeasured
	}
	scale := min(1, maxEdge/max(pixels.Width, pixels.Height))
	return core.Size{Width: max(1, pixels.Width*scale), Height: max(1, pixels.Height*scale)}
}

// picture draws what got holds at its own size.
func picture(got *core.Signal[content], name func() string, press func(core.PressEvent)) core.Node {
	if draw := got.GetUntracked().draw; draw != nil {
		return core.View{TestID: "picture", OnPress: press, Children: []core.Node{core.Func(draw)}}
	}
	return core.Image{
		TestID:     "picture",
		SourceFunc: func() core.ImageSource { return core.ImageSource{Data: got.Get().data} },
		ResizeMode: core.Contain,
		LabelFunc:  name,
		StyleFunc: func() core.Style {
			size := got.Get().size
			return core.Style{Width: core.Pt(size.Width), Height: core.Pt(size.Height)}
		},
		OnPress: press,
		OnLoad: func(pixels core.Size) {
			if c := got.GetUntracked(); c.size == unmeasured {
				c.size = laidOut(pixels)
				got.Set(c)
			}
		},
		OnError: func(error) { got.Set(content{failed: true}) },
	}
}

// loaded shows then once the picture is read, and says so when it cannot be shown.
func loaded(cx *core.Scope, got *core.Signal[content], then func(*core.Scope) core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	centered := core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10}
	return core.Group{
		core.Show{When: func() bool { return got.Get().ready() }, Then: then},
		core.Show{When: func() bool { return got.Get().failed }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "picture-unreadable", Style: centered, Children: []core.Node{
				theme.Icon(lucide.ImageOff, 28, colors.Muted),
				theme.Textf(func() string { return locales.PictureUnreadable(cx) }, 13, ui.Regular, colors.Muted),
			}}
		}},
		core.Show{When: func() bool { c := got.Get(); return !c.failed && !c.ready() }, Then: func(*core.Scope) core.Node {
			return core.View{Style: centered, Children: []core.Node{ui.Spinner{}}}
		}},
	}
}

// stage shows one picture that the pointer zooms and moves, with its zoom under it and tools beside that.
func stage(cx *core.Scope, got *core.Signal[content], name func() string, insets core.Edges, tools ...core.Node) core.Node {
	return loaded(cx, got, func(cx *core.Scope) core.Node {
		cam := new(camera.State)
		return camera.View{
			TestID: "picture-stage", State: cam, MinZoom: .02, MaxZoom: maxZoom, FitMargin: 16, FitInsets: insets,
			Content:  picture(got, name, nil),
			Children: []core.Node{core.Func(func(cx *core.Scope) core.Node { return zoomBar(cx, cam, tools) })},
		}
	})
}

// zoomBar says and changes how large the picture shows.
func zoomBar(cx *core.Scope, cam *camera.State, tools []core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	keys := core.KeyOptions{When: core.KeyNotEditing}
	cx.OnKeyWith("=", keys, cam.ZoomIn)
	cx.OnKeyWith("shift+=", keys, cam.ZoomIn)
	cx.OnKeyWith("-", keys, cam.ZoomOut)
	cx.OnKeyWith("0", keys, cam.Fit)
	buttons := []core.Node{
		motion.IconButton{TestID: "picture-zoom-out", Icon: lucide.Minus, LabelFunc: func() string { return locales.ModelZoomOut(cx) }, Disabled: func() bool { return !cam.CanZoomOut() }, OnPress: cam.ZoomOut},
		motion.Button{
			TestID: "picture-fit", LabelFunc: func() string { return locales.PictureFit(cx) }, Tooltip: core.Text{ContentFunc: func() string { return locales.PictureFit(cx) }},
			OnPress: func(core.PressEvent) { cam.Fit() },
			Style:   core.Style{MinWidth: core.Pt(52), Height: core.Pt(28), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: ui.RadiusSmall},
			Children: []core.Node{core.Text{
				TestID:      "picture-scale",
				ContentFunc: func() string { return strconv.Itoa(int(math.Round(cam.Zoom()*100))) + "%" },
				Style:       core.Style{FontSize: 12, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(colors.Text),
			}},
		},
		motion.IconButton{TestID: "picture-zoom-in", Icon: lucide.Plus, LabelFunc: func() string { return locales.ModelZoomIn(cx) }, Disabled: func() bool { return !cam.CanZoomIn() }, OnPress: cam.ZoomIn},
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(10), AlignItems: core.AlignCenter},
		Children: []core.Node{core.View{
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.All(3), BorderWidth: 1, CornerRadius: ui.RadiusControl},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Line()} },
			Children:  append(buttons, tools...),
		}},
	}
}

// pinchable shows one picture in room that fingers zoom and move. A double tap zooms in on its place, and back out.
func pinchable(cx *core.Scope, got *core.Signal[content], name func() string, room core.Size) core.Node {
	return loaded(cx, got, func(cx *core.Scope) core.Node {
		measured := core.NewMemo(cx, func() core.Size { return got.Get().size }).Get
		return core.Dynamic(func(cx *core.Scope) core.Node {
			size := measured()
			if size.Width <= 0 || size.Height <= 0 {
				// What draws itself says its size once it is laid out.
				return core.View{Style: core.Style{Position: core.Absolute, Opacity: core.Alpha(0)}, OnLayout: func(b core.Bounds) {
					c := got.GetUntracked()
					c.size = b.Size
					got.Set(c)
				}, Children: []core.Node{picture(got, name, nil)}}
			}
			fit := float32(min(1, room.Width/size.Width, room.Height/size.Height))
			ref, zoom := new(core.Ref), fit
			return core.Scroll{
				TestID: "picture-zoom", Ref: ref, HideIndicator: true, CenterContent: true,
				MinZoomScale: fit, MaxZoomScale: max(fit*4, 3), ZoomScale: fit,
				Style:    core.Style{Width: core.Pt(room.Width), Height: core.Pt(room.Height)},
				OnScroll: func(e core.ScrollEvent) { zoom = e.ZoomScale },
				Children: []core.Node{core.View{Style: core.Style{Width: core.Pt(size.Width), Height: core.Pt(size.Height)}, Children: []core.Node{
					picture(got, name, func(e core.PressEvent) {
						if e.Clicks != 2 {
							return
						}
						if zoom > fit*1.01 {
							ref.ZoomTo(fit, nil, true)
							return
						}
						ref.ZoomTo(max(fit*2.5, 1), &e.Position, true)
					}),
				}}},
			}
		})
	})
}

// File is the picture file open in the editor. Its button shows it in the viewer with the other pictures of its folder.
func File(cx *core.Scope, app *state.AppState) core.Node {
	file := core.NewMemoFunc(cx, func() state.Picture {
		t, _ := app.ActiveOpenFileTab()
		return state.Picture{Name: path.Base(t.Path), Path: t.Path, Data: t.Data}
	}, func(a, b state.Picture) bool {
		// The bytes of a file read again are other bytes, also where they say the same.
		return a.Path == b.Path && len(a.Data) == len(b.Data) && (len(a.Data) == 0 || &a.Data[0] == &b.Data[0])
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := file.Get()
		return core.Func(func(cx *core.Scope) core.Node {
			got := core.NewSignalFunc(cx, content{}, nil)
			if len(p.Data) > 0 {
				got.Set(contentOf(p.Data))
			}
			name := func() string { return p.Name }
			label := func() string { return locales.PictureExpand(cx) }
			open := func() { app.OpenFolderPicture(p.Path, p.Data) }
			if !ui.Touch(cx) {
				return stage(cx, got, name, core.Edges{Bottom: barRoom}, motion.IconButton{TestID: "picture-expand", Icon: lucide.Maximize2, LabelFunc: label, OnPress: open})
			}
			return inRoom(cx, func(cx *core.Scope, room core.Size) core.Node { return pinchable(cx, got, name, room) },
				core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(4), Bottom: core.Pt(4)}, Children: []core.Node{
					phone.IconButton{TestID: "picture-expand", Icon: lucide.Maximize2, Label: label, OnPress: open},
				}})
		})
	})
}

// inRoom shows what draws in the room it gets, drawn again when that changes, as when a device is turned, with over above it.
func inRoom(cx *core.Scope, draw func(cx *core.Scope, room core.Size) core.Node, over ...core.Node) core.Node {
	room := core.NewSignal(cx, core.Size{})
	return core.View{
		Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Position: core.Relative},
		OnLayout: func(b core.Bounds) { room.Set(b.Size) },
		Children: append([]core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			size := room.Get()
			if size.Width <= 0 || size.Height <= 0 {
				return core.Group{}
			}
			return core.Func(func(cx *core.Scope) core.Node { return draw(cx, size) })
		})}, over...),
	}
}

// Name is what the viewer and assistive technology call p.
func Name(cx *core.Scope, p state.Picture) string {
	return cmp.Or(p.Name, locales.LightboxTitle(cx))
}

// fileName is the name p is saved and shared under.
func fileName(p state.Picture, kind string) string {
	name := p.Name
	if p.Path != "" {
		name = filepath.Base(p.Path)
	} else if own := state.PictureURLName(p.URL); own != "" {
		name = own
	}
	if name == "" {
		name = "picture"
	}
	if path.Ext(name) == "" {
		switch kind {
		case "image/png":
			name += ".png"
		case "image/jpeg":
			name += ".jpg"
		case "image/gif":
			name += ".gif"
		case "image/webp":
			name += ".webp"
		}
	}
	return name
}
