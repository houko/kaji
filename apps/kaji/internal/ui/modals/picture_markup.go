package modals

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/markup"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// markupMaxEdge bounds the longer side of a marked copy. RenderDrawing takes at most 16 Mi pixels, which a square of this side has.
const markupMaxEdge = 4096

// pictureMarkupDialog draws boxes, arrows, strokes and numbered notes over a picture before it is sent.
func pictureMarkupDialog(cx *core.Scope, app *state.AppState) core.Node {
	width := func() core.Points { return min(cx.Env().Window().Width-40, 920) }
	busy := core.NewSignal(cx, false)
	return motion.Dialog{
		TestID:                 "picture-markup",
		Open:                   func() bool { return app.Markup.Get() != nil },
		TitleFunc:              func() string { return locales.MarkupTitle(cx) },
		NoCloseOnBackdropPress: true,
		StyleFunc:              func() core.Style { return core.Style{Width: core.Pt(width())} },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && !busy.GetUntracked() {
				app.Markup.Set(nil)
			}
		},
		Children: []core.Node{core.Show{
			When: func() bool { return app.Markup.Get() != nil },
			Then: func(cx *core.Scope) core.Node {
				return pictureMarkupBody(cx, app, core.Untracked(cx, app.Markup.Get), width, busy)
			},
		}},
	}
}

func pictureMarkupBody(cx *core.Scope, app *state.AppState, m *state.PictureMarkup, width func() core.Points, busy *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	picture := core.NewSignal[*image.RGBA](cx, nil)
	unreadable := core.NewSignal(cx, false)
	sheet := core.NewSignalFunc(cx, markup.Sheet{}, nil)
	tool := core.NewSignal(cx, markup.Box)
	busy.Set(false)

	ctx := cx.Context()
	go func() {
		pic, err := readMarkupPicture(ctx, app, m)
		cx.Post(func() {
			picture.Set(pic)
			unreadable.Set(err != nil)
		})
	}()

	pixels := func() core.Size {
		b := picture.Get().Bounds()
		return core.Size{Width: core.Points(b.Dx()), Height: core.Points(b.Dy())}
	}
	save := func() {
		pic, marks := picture.GetUntracked(), sheet.GetUntracked()
		if pic == nil || marks.Empty() || busy.GetUntracked() {
			return
		}
		busy.Set(true)
		size := core.Untracked(cx, pixels)
		d := cx.NewDrawing()
		d.DrawImageIn(core.ImageSource{Pixels: pic, Frozen: true}, 0, 0, float32(size.Width), float32(size.Height))
		markup.Draw(d, marks.Marks(), markup.Unit(size))
		cx.RenderDrawing(d, size, 1, func(img image.Image, err error) {
			if err != nil {
				busy.Set(false)
				app.NotifyError(err.Error())
				return
			}
			go func() {
				name, mimeType, data, err := encodeMarked(img, m.Attachment)
				cx.Post(func() {
					if err != nil {
						busy.Set(false)
						app.NotifyError(err.Error())
						return
					}
					app.SaveMarkup(m, name, mimeType, data, marks.Prompt(name), func(bool) { busy.Set(false) })
				})
			}()
		})
	}

	undo := func() { sheet.Set(sheet.GetUntracked().Undo()) }
	redo := func() { sheet.Set(sheet.GetUntracked().Redo()) }
	for combo, run := range map[string]func(){"mod+z": undo, "mod+shift+z": redo} {
		// In a note's field the keys undo typing.
		cx.OnKeyWith(combo, core.KeyOptions{When: core.KeyNotEditing}, func() {
			if !busy.GetUntracked() {
				run()
			}
		})
	}
	step := func(id string, icon func() *core.SVG, label func(*core.Scope) string, shortcut string, can func(markup.Sheet) bool, run func()) core.Node {
		return motion.IconButton{TestID: "markup-" + id, Icon: icon, LabelFunc: func() string { return label(cx) }, Shortcut: shortcut,
			Disabled: func() bool { return busy.Get() || !can(sheet.Get()) },
			OnPress:  run}
	}
	tools := make([]core.Node, 0, len(markup.Tools)+3)
	for _, t := range markup.Tools {
		tools = append(tools, motion.IconButton{TestID: "markup-" + string(t), Icon: markupIcon(t), LabelFunc: func() string { return markupLabel(cx, t) },
			Selected: func() bool { return tool.Get() == t },
			OnPress:  func() { tool.Set(t) }})
	}
	tools = append(tools, core.View{Style: core.Style{FlexGrow: 1}},
		step("undo", lucide.Undo2, locales.MarkupUndo, "mod+z", markup.Sheet.CanUndo, undo),
		step("redo", lucide.Redo2, locales.MarkupRedo, "mod+shift+z", markup.Sheet.CanRedo, redo))

	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: tools},
			core.Show{
				When: func() bool { return picture.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					return markupPicture(cx, m.Attachment.Name, core.Untracked(cx, picture.Get), core.Untracked(cx, pixels), width, tool, sheet, busy)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Height: core.Pt(320), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{core.Show{
							When: unreadable.Get,
							Then: func(cx *core.Scope) core.Node {
								return core.Text{ContentFunc: func() string { return locales.MarkupUnreadable(cx) }, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
							},
							Else: func(*core.Scope) core.Node { return ui.Spinner{} },
						}},
					}
				},
			},
			core.Show{
				When: func() bool { return len(sheet.Get().Notes()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(132), FlexShrink: core.NoShrink},
						Children: []core.Node{core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
							core.Each(func() []markup.Mark { return sheet.Get().Notes() }, func(n markup.Mark) int { return n.ID }, func(cx *core.Scope, item func() markup.Mark, index func() int) core.Node {
								id := item().ID
								number := func() string { return strconv.Itoa(index() + 1) }
								return core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
									Children: []core.Node{
										motion.Input{
											TestID:          "markup-note-text",
											Value:           func() string { return sheet.Get().Text(id) },
											OnChange:        func(text string) { sheet.Set(sheet.GetUntracked().SetText(id, text)) },
											PlaceholderFunc: func() string { return locales.MarkupNoteText(cx, number()) },
											LabelFunc:       func() string { return locales.MarkupNoteText(cx, number()) },
											AutoFocus:       true,
											Disabled:        busy.Get,
											Style:           core.Style{FlexGrow: 1},
										},
										motion.IconButton{
											TestID:    "markup-note-remove",
											Icon:      lucide.X,
											LabelFunc: func() string { return locales.MarkupNoteRemove(cx, number()) },
											Disabled:  busy.Get,
											OnPress:   func() { sheet.Set(sheet.GetUntracked().Remove(id)) },
										},
									},
								}
							}),
						}}},
					}
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
				Children: []core.Node{
					motion.Action{
						TextFunc: func() string { return locales.ActionCancel(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						Disabled: busy.Get,
						OnPress:  func() { app.Markup.Set(nil) },
					},
					motion.Action{
						TestID:   "markup-save",
						TextFunc: func() string { return locales.MarkupSave(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						Busy:     busy.Get,
						Disabled: func() bool { return busy.Get() || sheet.Get().Empty() },
						OnPress:  save,
					},
				},
			},
		},
	}
}

// markupPicture is the picture as large as the window allows, taking the drags that draw on it.
func markupPicture(cx *core.Scope, name string, pic *image.RGBA, size core.Size, width func() core.Points, tool *core.Signal[markup.Tool], sheet *core.Signal[markup.Sheet], busy *core.Signal[bool]) core.Node {
	unit := markup.Unit(size)
	// drawing is the mark under the pointer until it is let go.
	drawing := core.NewSignalFunc(cx, markup.Mark{}, nil)
	scale := func() core.Points {
		return max(min((width()-48)/size.Width, max(cx.Env().Window().Height-360, 160)/size.Height, 2), .01)
	}
	at := func(p core.Point) core.Point {
		k := core.Untracked(cx, scale)
		return core.Point{X: min(max(p.X/k, 0), size.Width), Y: min(max(p.Y/k, 0), size.Height)}
	}
	add := func(m markup.Mark) {
		next, _ := sheet.GetUntracked().Add(m)
		sheet.Set(next)
	}
	cover := core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}
	return core.View{
		TestID: "markup-picture",
		Label:  name,
		Style:  core.Style{AlignSelf: core.AlignCenter, FlexShrink: core.NoShrink, CornerRadius: 6, Overflow: core.Hidden, Cursor: core.CursorCrosshair},
		StyleFunc: func() core.Style {
			k := scale()
			return core.Style{Width: core.Pt(size.Width * k), Height: core.Pt(size.Height * k)}
		},
		OnPress: func(e core.PressEvent) {
			if tool.GetUntracked() == markup.Note && !busy.GetUntracked() {
				add(markup.Begin(markup.Note, at(e.Position)))
			}
		},
		OnPan: func(e core.PanEvent) {
			if busy.GetUntracked() {
				return
			}
			m, here := drawing.GetUntracked(), at(e.Position)
			if e.Phase == core.GestureBegan || len(m.Points) == 0 {
				// The drag is recognized a little after it started, so the mark starts where the pointer went down.
				m = markup.Begin(tool.GetUntracked(), at(core.Point{X: e.Position.X - e.Translation.X, Y: e.Position.Y - e.Translation.Y}))
			}
			m = m.To(here, unit)
			switch e.Phase {
			case core.GestureEnded:
				drawing.Set(markup.Mark{})
				if m.Drawn(unit) {
					add(m)
				}
			case core.GestureCancelled:
				drawing.Set(markup.Mark{})
			default:
				drawing.Set(m)
			}
		},
		Children: []core.Node{
			core.Image{Source: core.ImageSource{Pixels: pic, Frozen: true}, ResizeMode: core.Stretch, Style: cover},
			core.Canvas{
				Style: cover.Merge(core.Style{PointerEvents: core.PointerEventsNone}),
				Draw: func(d *core.Drawing, shown core.Size) {
					marks := sheet.Get().Marks()
					if m := drawing.Get(); len(m.Points) > 0 {
						marks = append(marks[:len(marks):len(marks)], m)
					}
					k := float32(shown.Width / size.Width)
					d.Save().Scale(k, k)
					markup.Draw(d, marks, unit)
					d.Restore()
				},
			},
		},
	}
}

func markupIcon(t markup.Tool) func() *core.SVG {
	switch t {
	case markup.Arrow:
		return lucide.ArrowUpRight
	case markup.Pen:
		return lucide.Pencil
	case markup.Note:
		return lucide.MessageSquare
	}
	return lucide.Square
}

func markupLabel(cx *core.Scope, t markup.Tool) string {
	switch t {
	case markup.Arrow:
		return locales.MarkupArrow(cx)
	case markup.Pen:
		return locales.MarkupPen(cx)
	case markup.Note:
		return locales.MarkupNote(cx)
	}
	return locales.MarkupBox(cx)
}

// readMarkupPicture reads and decodes m's picture upright, no larger than a marked copy may be.
func readMarkupPicture(ctx context.Context, app *state.AppState, m *state.PictureMarkup) (*image.RGBA, error) {
	data, err := app.ReadPicture(ctx, m.Cwd, m.Attachment)
	if err != nil {
		return nil, err
	}
	decoded, err := core.DecodeImage(ctx, data, core.DecodeImageOptions{MaxEdge: markupMaxEdge})
	if !errors.Is(err, core.ErrImageDecodeUnsupported) {
		return decoded.Image, err
	}
	// Without a platform, as in headless tests, Go decodes the common types.
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out, nil
}

// encodeMarked encodes the marked copy of att's picture: a JPEG stays one, as a photo would grow many times as a PNG, and anything else becomes a PNG.
func encodeMarked(img image.Image, att protocol.SessionAttachment) (name, mimeType string, data []byte, err error) {
	var b bytes.Buffer
	if att.MimeType == "image/jpeg" {
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 92})
		return markup.FileName(att.Name, ".jpg"), "image/jpeg", b.Bytes(), err
	}
	err = png.Encode(&b, img)
	return markup.FileName(att.Name, ".png"), "image/png", b.Bytes(), err
}
