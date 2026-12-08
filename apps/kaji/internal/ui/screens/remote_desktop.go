package screens

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// Zoom range of the remote screen on this device.
const (
	remoteMinZoom = 1.0
	remoteMaxZoom = 6.0
	// remoteWheelLine is how far a wheel or a touchpad scrolls per line it sends, in points; remoteTouchLine the same for a finger.
	remoteWheelLine = 40.0
	remoteTouchLine = 18.0
)

// RemoteDesktopView covers the app while RemoteDesktop.Open is on: the active host's screen, which taps, the mouse and the keyboard control.
func RemoteDesktopView(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	return core.Show{
		When: rd.Open.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.Modal{
				Presentation:   core.ModalFullScreen,
				OnRequestClose: func(string) { rd.Close() },
				StatusBar:      core.StatusBarSetting{Hidden: core.ToggleOn},
				Children:       []core.Node{remoteDesktopBody(cx, app)},
			}
		},
	}
}

func remoteDesktopBody(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	touch := ui.Touch(cx)
	keyboard := core.NewSignal(cx, false)
	// Sticky modifiers for the phone's key bar: they apply to the next key or typed character.
	mods := core.NewSignalFunc(cx, []string(nil), nil)
	cx.Effect(func() {
		if rd.Open.Get() {
			cx.Untrack(func() { rd.RefreshStatus(false) })
		}
	})
	sendKey := func(key string) {
		rd.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: key, Modifiers: mods.GetUntracked()})
		mods.Set(nil)
	}
	insets := core.Insets(cx)
	return core.View{
		TestID: "remote-desktop",
		Style:  core.Style{FlexGrow: 1, Background: core.RGB(0x0b0b0c)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Edges{Top: insets.Top + 6, Bottom: 6, Left: insets.Left + 8, Right: insets.Right + 8}, Background: core.RGB(0x161618)},
				Children: []core.Node{
					ui.IconButton{TestID: "remote-desktop-close", Icon: lucide.X, Size: 30, Tint: remoteIconTint, LabelFunc: func() string { return locales.RemoteDesktopClose(cx) }, OnPress: rd.Close},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Gap: 1},
						Children: []core.Node{
							ui.Textf(app.ActiveHostName, 13, ui.Semibold, func() core.Color { return core.RGB(0xf2f2f2) }),
							ui.Textf(func() string { return remotePhaseText(cx, rd) }, 11, ui.Regular, func() core.Color { return core.RGB(0x9a9aa0) }),
						},
					},
					core.Show{
						When: func() bool { return st(rd) != nil && len(st(rd).Displays) > 1 },
						Then: func(cx *core.Scope) core.Node {
							return ui.Select[int]{
								TestID: "remote-desktop-display",
								OptionsFunc: func() []ui.Option[int] {
									var out []ui.Option[int]
									for i, d := range st(rd).Displays {
										out = append(out, ui.Option[int]{Value: d.ID, Label: locales.RemoteDesktopDisplay(cx, fmt.Sprint(i+1))})
									}
									return out
								},
								Value:    rd.DisplayID.Get,
								OnChange: func(id int) { rd.DisplayID.Set(id); rd.Start() },
							}
						},
					},
					core.Show{
						When: func() bool { return touch },
						Then: func(cx *core.Scope) core.Node {
							return ui.IconButton{
								TestID: "remote-desktop-drag",
								Icon: func() *core.SVG {
									if rd.Drag.Get() {
										return lucide.Hand()
									}
									return lucide.MousePointer2()
								},
								Size:      30,
								Tint:      remoteIconTint,
								LabelFunc: func() string { return remoteDragLabel(cx, rd.Drag.Get()) },
								OnPress:   func() { rd.Drag.Set(!rd.Drag.GetUntracked()) },
							}
						},
					},
					core.Show{
						When: func() bool { return touch },
						Then: func(cx *core.Scope) core.Node {
							return ui.IconButton{TestID: "remote-desktop-keyboard", Icon: lucide.Keyboard, Size: 30, Tint: remoteIconTint, LabelFunc: func() string { return locales.RemoteDesktopKeyboard(cx) }, OnPress: func() { keyboard.Set(!keyboard.GetUntracked()) }}
						},
					},
				},
			},
			core.Show{
				When: func() bool { return rd.InputError.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "remote-desktop-input-error",
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 6, Bottom: 6, Left: 12, Right: 8}, Background: core.RGB(0x3a1d1d)},
						Children: []core.Node{
							core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: []core.Node{ui.Textf(rd.InputError.Get, 12, ui.Regular, func() core.Color { return core.RGB(0xffb4b4) })}},
							ui.IconButton{Icon: lucide.X, Size: 24, Tint: func() core.Color { return core.RGB(0xffb4b4) }, LabelFunc: func() string { return locales.RemoteDesktopDismiss(cx) }, OnPress: func() { rd.InputError.Set("") }},
						},
					}
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return rd.Phase.Get() == state.RemoteDesktopLive && rd.FrameSize.Get().Width > 0 },
						Then: func(cx *core.Scope) core.Node { return remoteScreen(cx, app, touch) },
						Else: func(cx *core.Scope) core.Node { return remoteNotice(cx, app) },
					},
				},
			},
			core.Show{
				When: func() bool { return touch && keyboard.Get() },
				Then: func(cx *core.Scope) core.Node { return remoteKeyBar(cx, app, mods, sendKey, insets) },
			},
			core.View{Style: core.Style{Height: core.Pt(insets.Bottom), Background: core.RGB(0x161618)}},
		},
	}
}

func st(rd *state.RemoteDesktopState) *protocol.RemoteDesktopStatus { return rd.Status.Get() }

// remoteIconTint is the top bar's icons, light on the view's dark bar whatever the app's theme.
func remoteIconTint() core.Color { return core.RGB(0xe6e6e8) }

func remoteDragLabel(cx *core.Scope, drag bool) string {
	if drag {
		return locales.RemoteDesktopModeDrag(cx)
	}
	return locales.RemoteDesktopModeScroll(cx)
}

func remotePhaseText(cx *core.Scope, rd *state.RemoteDesktopState) string {
	switch rd.Phase.Get() {
	case state.RemoteDesktopStarting:
		return locales.RemoteDesktopConnecting(cx)
	case state.RemoteDesktopLive:
		return locales.RemoteDesktopLive(cx)
	case state.RemoteDesktopEnded:
		return locales.RemoteDesktopEnded(cx)
	}
	return ""
}

// remoteNotice is what shows while there is no picture: connecting, why it cannot start, or why it ended, with what fixes it.
func remoteNotice(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	light := func() core.Color { return core.RGB(0xe6e6e8) }
	dim := func() core.Color { return core.RGB(0x9a9aa0) }
	return core.View{
		TestID: "remote-desktop-notice",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 12, Padding: core.All(24)},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					return rd.Phase.Get() == state.RemoteDesktopStarting || rd.Phase.Get() == state.RemoteDesktopLive
				},
				Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 20} },
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{AlignItems: core.AlignCenter, Gap: 12, MaxWidth: core.Pt(420)},
						Children: []core.Node{
							ui.Textf(func() string { return remoteNoticeTitle(cx, rd) }, 15, ui.Semibold, light),
							ui.Textf(rd.EndReason.Get, 12.5, ui.Regular, dim),
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap, JustifyContent: core.JustifyCenter},
								Children: []core.Node{
									core.Show{
										When: func() bool { s := st(rd); return s != nil && s.Supported && !s.Enabled },
										Then: func(cx *core.Scope) core.Node {
											return ui.Button{TestID: "remote-desktop-enable", TextFunc: func() string { return locales.RemoteDesktopEnable(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { rd.SetEnabled(true) }}
										},
									},
									core.Show{
										When: func() bool { return remoteNeedsGrant(st(rd)) },
										Then: func(cx *core.Scope) core.Node {
											return ui.Button{TestID: "remote-desktop-grant", TextFunc: func() string { return locales.RemoteDesktopRequestGrant(cx) }, Size: ui.SizeSmall, OnPress: func() { rd.RefreshStatus(true) }}
										},
									},
									ui.Button{TestID: "remote-desktop-retry", TextFunc: func() string { return locales.RemoteDesktopRetry(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: rd.Start},
								},
							},
						},
					}
				},
			},
		},
	}
}

func remoteNoticeTitle(cx *core.Scope, rd *state.RemoteDesktopState) string {
	s := st(rd)
	switch {
	case !rd.Supported():
		return locales.RemoteDesktopNeedsUpdate(cx)
	case s != nil && !s.Supported:
		return locales.RemoteDesktopUnsupported(cx)
	case s != nil && !s.Enabled:
		return locales.RemoteDesktopOff(cx)
	case remoteNeedsGrant(s):
		return locales.RemoteDesktopNeedsGrant(cx)
	}
	return locales.RemoteDesktopEnded(cx)
}

func remoteNeedsGrant(s *protocol.RemoteDesktopStatus) bool {
	return s != nil && s.Supported && (s.ScreenPermission == protocol.RemoteDesktopPermDenied || s.InputPermission == protocol.RemoteDesktopPermDenied)
}

// remoteScreen shows the frame fitted in its area, zoomed and panned on this device, and turns taps, the mouse, the wheel and keys into inputs on the host.
func remoteScreen(cx *core.Scope, app *state.AppState, touch bool) core.Node {
	rd := app.RemoteDesktop
	area := core.NewSignal(cx, core.Size{})
	zoom := core.NewSignal(cx, 1.0)
	// offset is where the picture's top left corner is in the area, in points.
	offset := core.NewSignal(cx, core.Point{})
	ref := &core.Ref{}

	// shownSize is the picture's size in the area, in points; tracked says whether a reactive caller depends on it.
	shownSize := func(tracked bool) (w, h float64) {
		a, f, z := area.GetUntracked(), rd.FrameSize.GetUntracked(), zoom.GetUntracked()
		if tracked {
			a, f, z = area.Get(), rd.FrameSize.Get(), zoom.Get()
		}
		if f.Width <= 0 || f.Height <= 0 || a.Width <= 0 {
			return 0, 0
		}
		s := math.Min(float64(a.Width)/float64(f.Width), float64(a.Height)/float64(f.Height)) * z
		return float64(f.Width) * s, float64(f.Height) * s
	}
	shown := func() (float64, float64) { return shownSize(true) }
	// clampOffset keeps a zoomed picture over the area and centers one smaller than it.
	clampOffset := func(o core.Point) core.Point {
		a := area.GetUntracked()
		w, h := shownSize(false)
		place := func(v, size, room float64) float64 {
			if size <= room {
				return (room - size) / 2
			}
			return math.Min(0, math.Max(room-size, v))
		}
		return core.Point{X: core.Points(place(float64(o.X), w, float64(a.Width))), Y: core.Points(place(float64(o.Y), h, float64(a.Height)))}
	}
	cx.Effect(func() {
		area.Get()
		rd.FrameSize.Get()
		z := zoom.Get()
		cx.Untrack(func() {
			if z <= remoteMinZoom {
				offset.Set(clampOffset(core.Point{}))
			} else {
				offset.Set(clampOffset(offset.GetUntracked()))
			}
		})
	})
	// norm turns a point in the area into the host display's 0..1 coordinates; ok is false off the picture.
	norm := func(p core.Point) (x, y float64, ok bool) {
		w, h := shownSize(false)
		o := offset.GetUntracked()
		if w <= 0 || h <= 0 {
			return 0, 0, false
		}
		x, y = (float64(p.X)-float64(o.X))/w, (float64(p.Y)-float64(o.Y))/h
		return x, y, x >= 0 && x <= 1 && y >= 0 && y <= 1
	}
	send := func(kind string, p core.Point, f func(*protocol.RemoteDesktopInput)) {
		x, y, ok := norm(p)
		// A scroll or a release off the picture still counts, at its nearest edge; a click there is no click on the host.
		if !ok && kind != protocol.RemoteInputUp && kind != protocol.RemoteInputScroll && kind != protocol.RemoteInputMove {
			return
		}
		in := protocol.RemoteDesktopInput{Kind: kind, X: clamp01(x), Y: clamp01(y)}
		if f != nil {
			f(&in)
		}
		rd.Send(in)
	}

	var panStart core.Point
	var panOffset core.Point
	var scrolled core.Point
	var pinchZoom float64
	var pinchAnchor [2]float64
	var wheel core.Point

	view := core.View{
		TestID: "remote-desktop-screen",
		Ref:    ref,
		Style:  core.Style{FlexGrow: 1, Overflow: core.Hidden},
		OnLayout: func(b core.Bounds) {
			area.Set(b.Size)
		},
		OnPinch: func(e core.GestureEvent) {
			switch e.Phase {
			case core.GestureBegan:
				pinchZoom = zoom.GetUntracked()
				x, y, _ := norm(e.Position)
				pinchAnchor = [2]float64{x, y}
			case core.GestureChanged:
				z := math.Max(remoteMinZoom, math.Min(remoteMaxZoom, pinchZoom*float64(e.Value)))
				zoom.Set(z)
				w, h := shownSize(false)
				offset.Set(clampOffset(core.Point{X: e.Position.X - core.Points(pinchAnchor[0]*w), Y: e.Position.Y - core.Points(pinchAnchor[1]*h)}))
			}
		},
		Children: []core.Node{
			core.Image{
				TestID:     "remote-desktop-frame",
				SourceFunc: rd.Frame.Get,
				StyleFunc: func() core.Style {
					w, h := shown()
					o := offset.Get()
					return core.Style{Position: core.Absolute, Left: core.Pt(o.X), Top: core.Pt(o.Y), Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h))}
				},
				LabelFunc: func() string { return locales.RemoteDesktopScreenLabel(cx, app.ActiveHostName()) },
			},
			// The host's pointer, which the frames do not draw.
			core.View{
				StyleFunc: func() core.Style {
					c, f := rd.Cursor.Get(), rd.FrameSize.Get()
					w, h := shown()
					if c.X < 0 || f.Width <= 0 {
						return core.Style{Display: core.DisplayNone}
					}
					o := offset.Get()
					x := float64(o.X) + float64(c.X)/float64(f.Width)*w
					y := float64(o.Y) + float64(c.Y)/float64(f.Height)*h
					return core.Style{Position: core.Absolute, Left: core.Pt(core.Points(x - 5)), Top: core.Pt(core.Points(y - 5)), Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5, Background: core.RGBA(0xffffff, 0.9), BorderWidth: 1.5, BorderColor: core.RGB(0x111111)}
				},
				PointerEvents: core.PointerEventsNone,
			},
		},
	}

	if touch {
		view.OnPress = func(e core.PressEvent) {
			send(protocol.RemoteInputClick, e.Position, func(in *protocol.RemoteDesktopInput) {
				in.Button, in.Clicks = protocol.RemoteButtonLeft, max(e.Clicks, 1)
			})
		}
		view.OnLongPress = func(e core.PressEvent) {
			send(protocol.RemoteInputClick, e.Position, func(in *protocol.RemoteDesktopInput) { in.Button, in.Clicks = protocol.RemoteButtonRight, 1 })
		}
		view.OnPan = func(e core.PanEvent) {
			start := core.Point{X: e.Position.X - e.Translation.X, Y: e.Position.Y - e.Translation.Y}
			switch {
			case rd.Drag.GetUntracked():
				switch e.Phase {
				case core.GestureBegan:
					send(protocol.RemoteInputDown, start, func(in *protocol.RemoteDesktopInput) { in.Button = protocol.RemoteButtonLeft })
					send(protocol.RemoteInputMove, e.Position, nil)
				case core.GestureChanged:
					send(protocol.RemoteInputMove, e.Position, nil)
				case core.GestureEnded, core.GestureCancelled:
					send(protocol.RemoteInputUp, e.Position, func(in *protocol.RemoteDesktopInput) { in.Button = protocol.RemoteButtonLeft })
				}
			case zoom.GetUntracked() > remoteMinZoom:
				// A zoomed picture moves under the finger.
				if e.Phase == core.GestureBegan {
					panOffset = offset.GetUntracked()
				}
				offset.Set(clampOffset(core.Point{X: panOffset.X + e.Translation.X, Y: panOffset.Y + e.Translation.Y}))
			default:
				// Natural scrolling: the content follows the finger.
				if e.Phase == core.GestureBegan {
					panStart, scrolled = start, core.Point{}
				}
				lines := func(t, done core.Points) int { return int((-float64(t))/remoteTouchLine) - int(done) }
				dx, dy := lines(e.Translation.X, scrolled.X), lines(e.Translation.Y, scrolled.Y)
				if dx != 0 || dy != 0 {
					scrolled.X += core.Points(dx)
					scrolled.Y += core.Points(dy)
					send(protocol.RemoteInputScroll, panStart, func(in *protocol.RemoteDesktopInput) { in.DX, in.DY = dx, dy })
				}
			}
		}
		return view
	}

	// Desktop: the pointer follows the mouse, buttons and the wheel pass through, and keys go to the host while the screen has the focus.
	view.Focusable = func() bool { return true }
	view.OnMouseMove = func(e core.MouseEvent) { send(protocol.RemoteInputMove, e.Position, nil) }
	view.OnMouseDown = func(e core.MouseButtonEvent) {
		ref.Focus()
		if b, ok := remoteButton(e.Button); ok {
			send(protocol.RemoteInputDown, e.Position, func(in *protocol.RemoteDesktopInput) { in.Button = b })
		}
	}
	view.OnMouseUp = func(e core.MouseButtonEvent) {
		if b, ok := remoteButton(e.Button); ok {
			send(protocol.RemoteInputUp, e.Position, func(in *protocol.RemoteDesktopInput) { in.Button = b })
		}
	}
	view.OnContextMenu = func(core.ContextMenuEvent) {}
	view.OnWheel = func(e core.WheelEvent) {
		wheel.X += e.Delta.X
		wheel.Y += e.Delta.Y
		dx, dy := int(float64(wheel.X)/remoteWheelLine), int(float64(wheel.Y)/remoteWheelLine)
		if dx == 0 && dy == 0 {
			return
		}
		wheel.X -= core.Points(float64(dx) * remoteWheelLine)
		wheel.Y -= core.Points(float64(dy) * remoteWheelLine)
		send(protocol.RemoteInputScroll, e.Position, func(in *protocol.RemoteDesktopInput) { in.DX, in.DY = dx, dy })
	}
	view.OnKeyDown = func(e core.KeyEvent) bool {
		key := remoteKeyName(e.Key)
		if key == "" {
			return true
		}
		rd.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: key, Modifiers: remoteModifiers(e.Modifiers)})
		return true
	}
	return view
}

func clamp01(v float64) float64 { return math.Min(1, math.Max(0, v)) }

func remoteButton(b core.MouseButton) (string, bool) {
	switch b {
	case core.MouseButtonLeft:
		return protocol.RemoteButtonLeft, true
	case core.MouseButtonRight:
		return protocol.RemoteButtonRight, true
	case core.MouseButtonMiddle:
		return protocol.RemoteButtonMiddle, true
	}
	return "", false
}

// remoteKeyName maps NSGo's key name to the protocol's; a modifier pressed alone is no key of its own, it rides on the next one.
func remoteKeyName(k string) string {
	switch k {
	case "shift", "ctrl", "alt", "meta", "":
		return ""
	}
	return k
}

func remoteModifiers(m core.Modifiers) []string {
	var out []string
	if m.Shift {
		out = append(out, protocol.RemoteModShift)
	}
	if m.Control {
		out = append(out, protocol.RemoteModCtrl)
	}
	if m.Alt {
		out = append(out, protocol.RemoteModAlt)
	}
	if m.Platform {
		out = append(out, protocol.RemoteModMeta)
	}
	return out
}

// remoteKeyBar is the phone's keyboard: a field whose text is typed on the host, the keys a phone keyboard lacks, and modifiers that hold for the next key.
func remoteKeyBar(cx *core.Scope, app *state.AppState, mods *core.Signal[[]string], sendKey func(string), insets core.Edges) core.Node {
	rd := app.RemoteDesktop
	draft := core.NewSignal(cx, "")
	modButton := func(mod, label string) core.Node {
		on := func() bool {
			for _, m := range mods.Get() {
				if m == mod {
					return true
				}
			}
			return false
		}
		toggle := func() {
			cur := mods.GetUntracked()
			next := make([]string, 0, len(cur)+1)
			had := false
			for _, m := range cur {
				if m == mod {
					had = true
					continue
				}
				next = append(next, m)
			}
			if !had {
				next = append(next, mod)
			}
			mods.Set(next)
		}
		return remoteKeyCap(cx, "remote-desktop-mod-"+mod, label, on, toggle)
	}
	key := func(id, label, k string) core.Node {
		return remoteKeyCap(cx, "remote-desktop-key-"+id, label, nil, func() { sendKey(k) })
	}
	return core.View{
		TestID: "remote-desktop-keybar",
		Style:  core.Style{Gap: 6, Padding: core.Edges{Top: 8, Bottom: 6, Left: insets.Left + 8, Right: insets.Right + 8}, Background: core.RGB(0x161618)},
		Children: []core.Node{
			core.Scroll{
				Horizontal:    true,
				HideIndicator: true,
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							modButton(protocol.RemoteModMeta, "⌘"),
							modButton(protocol.RemoteModCtrl, "⌃"),
							modButton(protocol.RemoteModAlt, "⌥"),
							modButton(protocol.RemoteModShift, "⇧"),
							key("esc", "esc", protocol.RemoteKeyEscape),
							key("tab", "⇥", protocol.RemoteKeyTab),
							key("left", "←", protocol.RemoteKeyLeft),
							key("up", "↑", protocol.RemoteKeyUp),
							key("down", "↓", protocol.RemoteKeyDown),
							key("right", "→", protocol.RemoteKeyRight),
							key("backspace", "⌫", protocol.RemoteKeyBackspace),
							key("enter", "⏎", protocol.RemoteKeyEnter),
						},
					},
				},
			},
			ui.Input{
				TestID:          "remote-desktop-type",
				Value:           draft.Get,
				OnChange:        draft.Set,
				PlaceholderFunc: func() string { return locales.RemoteDesktopTypePlaceholder(cx) },
				AutoFocus:       true,
				NoAutoCorrect:   true,
				AutoCapitalize:  core.AutoCapitalizeNone,
				ReturnKeyType:   core.ReturnKeySend,
				SubmitBehavior:  core.SubmitBehaviorSubmit,
				OnSubmit: func(text string) {
					if text == "" {
						sendKey(protocol.RemoteKeyEnter)
						return
					}
					if m := mods.GetUntracked(); len(m) > 0 {
						// With a modifier held, each character is a shortcut (⌘C), not text.
						for _, r := range text {
							rd.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: string(r), Modifiers: m})
						}
						mods.Set(nil)
					} else {
						rd.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: text})
					}
					draft.Set("")
				},
			},
		},
	}
}

// remoteKeyCap is a key of the key bar, drawn in the view's own dark palette whatever the app's theme; held, when set, fills it while it holds for the next key.
func remoteKeyCap(cx *core.Scope, testID, label string, held func() bool, press func()) core.Node {
	on := func() bool { return held != nil && held() }
	return core.View{
		TestID:  testID,
		Role:    core.RoleButton,
		Label:   label,
		OnPress: func(core.PressEvent) { press() },
		StyleFunc: func() core.Style {
			bg := core.RGB(0x2c2c30)
			if on() {
				bg = core.RGB(0x2f6fed)
			}
			return core.Style{MinWidth: core.Pt(40), Height: core.Pt(34), Padding: core.Edges{Left: 10, Right: 10}, CornerRadius: 7, Background: bg, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
		},
		Children: []core.Node{ui.Text(label, 15, ui.Medium, func() core.Color { return core.RGB(0xf2f2f4) })},
	}
}

// RemoteControlNotice tells the host's user their computer is being controlled, by whom, and ends it.
func RemoteControlNotice(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	return core.Show{
		When: func() bool { return len(rd.ControlledBy()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "remote-control-notice",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Edges{Top: 6, Bottom: 6, Left: 12, Right: 8}, Background: core.RGB(0xc2410c)},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
						Children: []core.Node{
							ui.Textf(func() string { return remoteControlledText(cx, rd.ControlledBy()) }, 12.5, ui.Semibold, func() core.Color { return core.RGB(0xffffff) }),
						},
					},
					core.View{
						TestID:    "remote-control-disconnect",
						Role:      core.RoleButton,
						LabelFunc: func() string { return locales.RemoteDesktopDisconnect(cx) },
						OnPress:   func(core.PressEvent) { rd.StopAll() },
						Style:     core.Style{Height: core.Pt(26), Padding: core.Edges{Left: 12, Right: 12}, CornerRadius: 6, Background: core.RGB(0xffffff), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children:  []core.Node{ui.Textf(func() string { return locales.RemoteDesktopDisconnect(cx) }, 12.5, ui.Semibold, func() core.Color { return core.RGB(0xc2410c) })},
					},
				},
			}
		},
	}
}

func remoteControlledText(cx *core.Scope, sessions []protocol.RemoteDesktopSession) string {
	name := ""
	for _, s := range sessions {
		if s.ClientName != "" {
			name = s.ClientName
			break
		}
	}
	if name == "" {
		return locales.RemoteDesktopBeingControlled(cx)
	}
	return locales.RemoteDesktopBeingControlledBy(cx, name)
}
