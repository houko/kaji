package pictures

import (
	"math"
	"net/http"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// turnButton is the size of the buttons that change the picture.
const turnButton core.Points = 40

// Viewer covers the app with the pictures of app.PictureShow.
func Viewer(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.PictureShow.Get() != nil }, Then: func(cx *core.Scope) core.Node {
		show := app.PictureShow.GetUntracked()
		v := &viewer{app: app, pictures: show.Pictures, at: core.NewSignal(cx, show.At), read: map[int]*core.Signal[content]{}, scope: cx, touch: ui.Touch(cx)}
		return core.Modal{
			TestID: "picture-viewer", Presentation: core.ModalFullScreen, Animation: core.ModalFade,
			LabelFunc:      func() string { return Name(cx, v.current()) },
			OnRequestClose: func(string) { v.close() },
			Style:          core.Style{FlexGrow: 1}, StyleFunc: theme.Filled(ui.ColorsOf(cx).Inset),
			Children: []core.Node{core.Func(v.render)},
		}
	}}
}

type viewer struct {
	app      *state.AppState
	pictures []state.Picture
	at       *core.Signal[int]
	// read holds the pictures read so far, by their place. They last as long as scope, the viewer's.
	read  map[int]*core.Signal[content]
	scope *core.Scope
	touch bool
}

func (v *viewer) close() { v.app.PictureShow.Set(nil) }

func (v *viewer) current() state.Picture { return v.pictures[v.at.Get()] }

// content is picture i, which is read once.
func (v *viewer) content(i int) *core.Signal[content] {
	got, ok := v.read[i]
	if !ok {
		got = read(v.scope, v.app, v.pictures[i])
		v.read[i] = got
	}
	return got
}

func (v *viewer) turn(by int) {
	if v.canTurn(v.at.GetUntracked(), by) {
		v.at.Set(v.at.GetUntracked() + by)
	}
}

func (v *viewer) canTurn(from, by int) bool { return from+by >= 0 && from+by < len(v.pictures) }

func (v *viewer) render(cx *core.Scope) core.Node {
	var room core.Edges
	body := v.pager
	if v.touch {
		safe := core.Insets(cx)
		room = core.Edges{Top: safe.Top, Left: safe.Left + 4, Right: safe.Right + 4}
	} else {
		// The window's own buttons lie over the ends of the bar.
		bar := desktop.TitleBar(cx)
		room = core.Edges{Left: bar.Left + 12, Right: bar.Right + 8}
		body = v.desk
		keys := core.KeyOptions{When: core.KeyNotEditing}
		cx.OnKeyWith("left", keys, func() { v.turn(-1) })
		cx.OnKeyWith("right", keys, func() { v.turn(1) })
		cx.OnKeyWith("mod+c", keys, func() { v.copy(cx, func() {}) })
		cx.OnKeyWith("mod+s", keys, func() { v.save(cx, func() {}) })
	}
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: room, MinHeight: core.Pt(44 + room.Top), FlexShrink: core.NoShrink}, Children: v.header(cx)},
		core.Func(body),
	}}
}

func (v *viewer) header(cx *core.Scope) []core.Node {
	colors := ui.ColorsOf(cx)
	words := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Text{TestID: "picture-name", ContentFunc: func() string { return Name(cx, v.current()) }, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontWeight: ui.Semibold, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
		core.Show{When: func() bool { return len(v.pictures) > 1 }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "picture-count", ContentFunc: func() string { return strconv.Itoa(v.at.Get()+1) + " / " + strconv.Itoa(len(v.pictures)) }, MaxLines: 1,
				Style: core.Style{FontSize: 12, FlexShrink: core.NoShrink, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(colors.Muted)}
		}},
	}}
	ready := func() bool { return v.content(v.at.Get()).Get().ready() }
	// What draws itself is no file to save or share.
	file := func(n core.Node) core.Node {
		return core.Show{When: func() bool { return v.current().Draw == nil }, Then: func(*core.Scope) core.Node { return n }}
	}
	closing := v.tool(cx, "picture-close", lucide.X, locales.ActionClose, func() bool { return true }, func(func()) { v.close() })
	copying := v.tool(cx, "picture-copy", lucide.Copy, locales.ActionCopy, ready, func(done func()) { v.copy(cx, done) })
	saving := v.tool(cx, "picture-save", lucide.Download, locales.ActionSave, ready, func(done func()) { v.save(cx, done) })
	if v.touch {
		sharing := v.tool(cx, "picture-share", lucide.Share2, locales.PictureShare, ready, func(func()) { v.share(cx) })
		return []core.Node{closing, words, copying, file(saving), file(sharing)}
	}
	marking := core.Show{
		When: func() bool {
			return v.current().Attachment != nil && !v.app.CompactLayout.Get() && cx.Env().CanRenderDrawings()
		},
		Then: func(cx *core.Scope) core.Node {
			return motion.IconButton{TestID: "lightbox-markup", Icon: lucide.Pencil, LabelFunc: func() string { return locales.MarkupTitle(cx) }, OnPress: func() {
				att := *core.Untracked(cx, v.current).Attachment
				v.close()
				v.app.MarkUpComposerPicture(att)
			}}
		},
	}
	return []core.Node{words, marking, copying, file(saving), closing}
}

// tool is a button of the bar. It shows a check for a moment once run says it is done.
func (v *viewer) tool(cx *core.Scope, id string, icon func() *core.SVG, label func(*core.Scope) string, ready func() bool, run func(done func())) core.Node {
	done := core.NewSignal(cx, false)
	var stop func() bool
	shown := func() *core.SVG {
		if done.Get() {
			return lucide.Check()
		}
		return icon()
	}
	press := func() {
		run(func() {
			if stop != nil {
				stop()
			}
			done.Set(true)
			stop = cx.AfterFunc(doneFor, func() { done.Set(false) })
		})
	}
	name, disabled := func() string { return label(cx) }, func() bool { return !ready() }
	if v.touch {
		return phone.IconButton{TestID: id, Icon: shown, Label: name, Disabled: disabled, OnPress: press}
	}
	return motion.IconButton{TestID: id, Icon: shown, LabelFunc: name, Disabled: disabled, OnPress: press}
}

// desk shows one picture, with the buttons to its neighbors at its sides.
func (v *viewer) desk(cx *core.Scope) core.Node {
	insets := core.Edges{Bottom: barRoom}
	var turns []core.Node
	if len(v.pictures) > 1 {
		insets.Left, insets.Right = turnButton+16, turnButton+16
		turns = []core.Node{
			v.turner(cx, "picture-previous", lucide.ChevronLeft, locales.PicturePrevious, -1, core.Style{Left: core.Pt(12)}),
			v.turner(cx, "picture-next", lucide.ChevronRight, locales.PictureNext, 1, core.Style{Right: core.Pt(12)}),
		}
	}
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Position: core.Relative}, Children: append([]core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			i := v.at.Get()
			return core.Func(func(cx *core.Scope) core.Node {
				return stage(cx, v.content(i), func() string { return Name(cx, v.pictures[i]) }, insets)
			})
		}),
	}, turns...)}
}

func (v *viewer) turner(cx *core.Scope, id string, icon func() *core.SVG, label func(*core.Scope) string, by int, side core.Style) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style:         core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(barRoom), JustifyContent: core.JustifyCenter}.Merge(side),
		Children: []core.Node{motion.IconButton{
			TestID: id, Icon: icon, Size: turnButton, IconSize: 20, LabelFunc: func() string { return label(cx) },
			Disabled: func() bool { return !v.canTurn(v.at.Get(), by) }, OnPress: func() { v.turn(by) },
		}},
	}
}

// pager lays the pictures side by side. A swipe changes them, and a pinch or a double tap zooms the one on screen.
func (v *viewer) pager(cx *core.Scope) core.Node {
	return inRoom(cx, func(cx *core.Scope, room core.Size) core.Node {
		pages := make([]core.Node, len(v.pictures))
		for i := range v.pictures {
			near := core.NewMemo(cx, func() bool { d := v.at.Get() - i; return d >= -1 && d <= 1 }).Get
			pages[i] = core.View{Style: core.Style{Width: core.Pt(room.Width), Height: core.Pt(room.Height), FlexShrink: core.NoShrink}, Children: []core.Node{
				// Only the picture on screen and its neighbors are drawn, so many of them take little memory.
				core.Show{When: near, Then: func(cx *core.Scope) core.Node {
					return pinchable(cx, v.content(i), func() string { return Name(cx, v.pictures[i]) }, room)
				}},
			}}
		}
		return core.Scroll{
			TestID: "picture-pages", Horizontal: true, HideIndicator: true,
			Behavior:      core.ScrollBehavior{Paging: true},
			ContentOffset: core.Point{X: room.Width * core.Points(v.at.GetUntracked())},
			Style:         core.Style{Width: core.Pt(room.Width), Height: core.Pt(room.Height)},
			OnScroll: func(e core.ScrollEvent) {
				v.at.Set(min(max(int(math.Round(float64(e.Offset.X/room.Width))), 0), len(v.pictures)-1))
			},
			Children: []core.Node{core.View{Style: core.Style{Direction: core.Row}, Children: pages}},
		}
	})
}

// shown is the picture on screen as a file to hand on, whose Data is empty until it is read.
func (v *viewer) shown() core.SharedFile {
	i := v.at.GetUntracked()
	data := v.content(i).GetUntracked().data
	kind := http.DetectContentType(data)
	return core.SharedFile{Name: fileName(v.pictures[i], kind), MIME: kind, Data: data}
}

func (v *viewer) copy(cx *core.Scope, done func()) {
	if p := v.pictures[v.at.GetUntracked()]; p.Copy != nil {
		p.Copy(cx)
		done()
		return
	}
	if f := v.shown(); len(f.Data) > 0 {
		cx.SetClipboardImage(f.Data)
		done()
	}
}

// save puts the picture among the photos of a phone, and elsewhere where the user chooses.
func (v *viewer) save(cx *core.Scope, done func()) {
	f := v.shown()
	if len(f.Data) == 0 {
		return
	}
	if os := cx.Env().OS(); os != core.OSIOS && os != core.OSAndroid {
		v.app.SaveHere(f.Name, f.Data)
		return
	}
	cx.SavePhoto(core.PhotoSaveOptions{Name: f.Name, MIME: f.MIME, Data: f.Data}, func(saved bool, _ string, err error) {
		switch {
		case err != nil:
			// Without the photo library, as when the user keeps it from the app, the picture can still be saved as a file.
			v.app.SaveHere(f.Name, f.Data)
		case saved:
			done()
		}
	})
}

func (v *viewer) share(cx *core.Scope) {
	f := v.shown()
	if len(f.Data) == 0 {
		return
	}
	cx.Share(core.ShareOptions{Files: []core.SharedFile{f}}, func(_ bool, err error) {
		if err != nil {
			v.app.NotifyError(err.Error())
		}
	})
}
