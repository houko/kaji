package screens

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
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
				Presentation: core.ModalFullScreen,
				OnRequestClose: func(string) {
					// The system's way back leaves the full screen first.
					if rd.Full.GetUntracked() {
						rd.Full.Set(false)
						return
					}
					rd.Close()
				},
				StatusBarFunc: func() core.StatusBarSetting {
					s := core.StatusBarSetting{Hidden: core.ToggleOn}
					if rd.Full.Get() {
						s.Immersive = core.ToggleOn
					}
					return s
				},
				Children: []core.Node{remoteDesktopBody(cx, app)},
			}
		},
	}
}

// deviceOption marks the options of the video session's display menu that are devices.
const deviceOption = "device:"

func remoteDesktopBody(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	touch := ui.Touch(cx)
	keyboard := core.NewSignal(cx, false)
	mods := newStickyModifiers(cx)
	cx.Effect(func() {
		if rd.Open.Get() {
			cx.Untrack(rd.RefreshStatus)
		}
	})
	cx.Cleanup(rd.StopWatchingGrants)
	insets := core.Insets(cx)
	side := core.Points(8)
	if !touch {
		side = 12
	}
	// around is the room kept free around the picture.
	around := func(full bool) core.Edges {
		if full {
			return core.Edges{}
		}
		return core.Edges{Left: insets.Left + side, Right: insets.Right + side, Bottom: remoteAreaBottom(touch, side)}
	}
	return core.View{
		TestID:    "remote-desktop",
		StyleFunc: func() core.Style { return core.Style{FlexGrow: 1, Background: remoteTheme(cx).Background} },
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					s := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Edges{Top: insets.Top + 8, Bottom: 8, Left: insets.Left + side, Right: insets.Right + side}}
					if rd.Full.Get() {
						s.Display = core.DisplayNone
					}
					return s
				},
				Children: []core.Node{
					remoteRoundButton(cx, "remote-desktop-close", lucide.X, func() string { return locales.RemoteDesktopClose(cx) }, rd.Close),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Gap: 2},
						Children: []core.Node{
							core.View{TestID: "relay-channel", Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter}, Children: []core.Node{
								motion.Portrait("luna", 30),
								core.Text{ContentFunc: func() string { return locales.CampusMessage(cx) + "  ·  " + app.ActiveHostName() }, MaxLines: 1, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 15, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(func() core.Color { return remoteTheme(cx).Text })},
							}},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
								Children: []core.Node{
									core.View{StyleFunc: func() core.Style {
										return core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: remotePhaseColor(remoteTheme(cx), rd.Phase.Get())}
									}},
									theme.Textf(func() string { return remotePhaseText(cx, rd) }, 12, ui.Regular, func() core.Color { return remoteTheme(cx).Dim }),
								},
							},
						},
					},
					core.Show{
						When: func() bool { v := len(rd.VideoDisplays.Get().IDs); return v > 1 || v == 1 && len(rd.Devices()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Select[string]{
								TestID: "remote-desktop-video-display",
								OptionsFunc: func() []ui.Option[string] {
									var out []ui.Option[string]
									for i, id := range rd.VideoDisplays.Get().IDs {
										out = append(out, ui.Option[string]{Value: id, Label: locales.RemoteDesktopDisplay(cx, fmt.Sprint(i+1))})
									}
									for _, d := range rd.Devices() {
										out = append(out, ui.Option[string]{Value: deviceOption + strconv.Itoa(d.ID), Label: d.Name})
									}
									return out
								},
								Value: func() string { return rd.VideoDisplays.Get().Shown },
								OnChange: func(id string) {
									if device, ok := strings.CutPrefix(id, deviceOption); ok {
										if n, err := strconv.Atoi(device); err == nil {
											rd.ShowDisplay(n)
										}
										return
									}
									if rd.SelectVideoDisplay != nil {
										rd.SelectVideoDisplay(id)
									}
								},
							}
						},
					},
					core.Show{
						When: func() bool { return rd.Video.Get() == 0 && st(rd) != nil && len(st(rd).Displays) > 1 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Select[int]{
								TestID: "remote-desktop-display",
								OptionsFunc: func() []ui.Option[int] {
									var out []ui.Option[int]
									for i, d := range st(rd).Displays {
										label := d.Name
										if !d.IsDevice() {
											label = locales.RemoteDesktopDisplay(cx, fmt.Sprint(i+1))
										}
										out = append(out, ui.Option[int]{Value: d.ID, Label: label})
									}
									return out
								},
								Value:    rd.DisplayID.Get,
								OnChange: rd.ShowDisplay,
							}
						},
					},
					core.Show{
						When: func() bool {
							return rd.CanSharp.Get() || rd.CanSave.Get() || rd.CanPrivate.Get() || rd.HasSound.Get() || rd.CanClip.Get()
						},
						Then: func(cx *core.Scope) core.Node { return remoteOptions(cx, app) },
					},
				},
			},
			core.Show{
				When: func() bool { return rd.InputError.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "remote-desktop-input-error",
						StyleFunc: func() core.Style {
							c := remoteTheme(cx)
							return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Margin: core.Edges{Left: insets.Left + side, Right: insets.Right + side, Bottom: 8},
								Padding: core.Edges{Top: 8, Bottom: 8, Left: 12, Right: 6}, CornerRadius: 12, Background: c.ErrorFill, BorderWidth: 1, BorderColor: c.ErrorBorder}
						},
						Children: []core.Node{
							theme.Icon(lucide.TriangleAlert, 16, func() core.Color { return remoteTheme(cx).Danger }),
							core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: []core.Node{theme.Textf(rd.InputError.Get, 12.5, ui.Regular, func() core.Color { return remoteTheme(cx).ErrorText })}},
							motion.IconButton{Icon: lucide.X, Size: 26, Tint: func() core.Color { return remoteTheme(cx).ErrorText }, LabelFunc: func() string { return locales.RemoteDesktopDismiss(cx) }, OnPress: func() { rd.InputError.Set("") }},
						},
					}
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Padding: around(rd.Full.Get())}
				},
				OnLayout: func(b core.Bounds) {
					e := around(rd.Full.GetUntracked())
					w, h := b.Size.Width-e.Left-e.Right, b.Size.Height-e.Bottom
					// The key bar takes height for a while; only another width is another shape.
					if w != rd.ViewSize.GetUntracked().Width {
						rd.ViewSize.Set(core.Size{Width: w, Height: h})
						rd.Refit()
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return rd.Video.Get() != 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Dynamic(func(cx *core.Scope) core.Node {
								rd.Video.Get()
								// Only another session replaces the view: a change of theme must not end the one it shows.
								return core.Untracked(cx, func() core.Node { return remoteVideo(cx, app, touch) })
							})
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return rd.Phase.Get() == state.RemoteDesktopLive && rd.FrameSize.Get().Width > 0 },
								Then: func(cx *core.Scope) core.Node { return remoteScreen(cx, app, touch) },
								Else: func(cx *core.Scope) core.Node {
									return core.Show{When: func() bool { return !rd.Resuming.Get() }, Then: func(cx *core.Scope) core.Node { return remoteNotice(cx, app) }}
								},
							}
						},
					},
					core.Show{When: rd.Resuming.Get, Then: func(cx *core.Scope) core.Node {
						return remoteStill(cx, rd, around)
					}},
					core.Show{When: rd.ClipOffer.Get, Then: func(cx *core.Scope) core.Node { return remoteClipOffer(cx, app) }},
					core.Show{
						When: func() bool { return touch && !rd.Full.Get() },
						Then: func(cx *core.Scope) core.Node { return remoteDock(cx, rd, keyboard) },
					},
					core.Show{When: rd.Full.Get, Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:    core.Style{Position: core.Absolute, Top: core.Pt(insets.Top + 8), Right: core.Pt(insets.Right + 8), Opacity: core.Alpha(0.6)},
							Children: []core.Node{remoteRoundButton(cx, "remote-desktop-full-leave", lucide.Minimize2, func() string { return locales.RemoteDesktopFullLeave(cx) }, func() { rd.Full.Set(false) })},
						}
					}},
					remoteUnlock(cx, app),
					remoteTransfers(cx, rd, touch, insets.Right+side, remoteAreaBottom(touch, side)),
				},
			},
			motion.Reveal{
				When: func() bool { return touch && keyboard.Get() && !rd.Full.Get() },
				Then: func(cx *core.Scope) core.Node { return remoteKeyBar(cx, app, mods, insets) },
				Else: func(cx *core.Scope) core.Node {
					return core.View{StyleFunc: func() core.Style {
						if rd.Full.Get() {
							return core.Style{Height: core.Pt(0)}
						}
						return core.Style{Height: core.Pt(insets.Bottom)}
					}}
				},
			},
		},
	}
}

// remoteColors is the remote view's palette, one for the app's light theme and one for its dark theme.
type remoteColors struct {
	Background, Surface, SurfaceHover, Hairline, Selected, Shadow core.Color
	Text, Dim, Accent, OnAccent, Danger, Live, Starting           core.Color
	ErrorFill, ErrorBorder, ErrorText                             core.Color
	KeyBar, Key, KeyPressed, KeyShadow, Field                     core.Color
	Capsule, CapsuleBorder, CapsuleShadow                         core.Color
}

var (
	remoteDark = remoteColors{
		Background: core.RGB(0x000000), Surface: core.RGBA(0x2c2c2e, 0.78), SurfaceHover: core.RGB(0x3a3a3c), Hairline: core.RGBA(0xffffff, 0.10),
		Selected: core.RGBA(0xffffff, 0.16), Shadow: core.RGBA(0x000000, 0.45),
		Text: core.RGB(0xf5f5f7), Dim: core.RGB(0x98989f), Accent: core.RGB(0x0a84ff), OnAccent: core.RGB(0xffffff), Danger: core.RGB(0xff6961),
		Live: core.RGB(0x30d158), Starting: core.RGB(0xffd60a),
		ErrorFill: core.RGBA(0xff453a, 0.16), ErrorBorder: core.RGBA(0xff453a, 0.35), ErrorText: core.RGB(0xffd1ce),
		KeyBar: core.RGB(0x1c1c1e), Key: core.RGB(0x3a3a3c), KeyPressed: core.RGB(0x545458), KeyShadow: core.RGBA(0x000000, 0.5), Field: core.RGB(0x2c2c2e),
		Capsule: core.RGBA(0x1c1c1e, 0.94), CapsuleBorder: core.RGBA(0xffffff, 0.14), CapsuleShadow: core.RGBA(0x000000, 0.35),
	}
	remoteLight = remoteColors{
		Background: core.RGB(0xf2f2f7), Surface: core.RGBA(0xffffff, 0.85), SurfaceHover: core.RGB(0xe5e5ea), Hairline: core.RGBA(0x000000, 0.10),
		Selected: core.RGBA(0x000000, 0.08), Shadow: core.RGBA(0x000000, 0.15),
		Text: core.RGB(0x1c1c1e), Dim: core.RGB(0x6e6e73), Accent: core.RGB(0x007aff), OnAccent: core.RGB(0xffffff), Danger: core.RGB(0xd70015),
		Live: core.RGB(0x248a3d), Starting: core.RGB(0xc93400),
		ErrorFill: core.RGBA(0xff3b30, 0.10), ErrorBorder: core.RGBA(0xff3b30, 0.30), ErrorText: core.RGB(0xa50e0e),
		KeyBar: core.RGB(0xd1d3d9), Key: core.RGB(0xffffff), KeyPressed: core.RGB(0xbcc0c8), KeyShadow: core.RGBA(0x000000, 0.25), Field: core.RGB(0xffffff),
		Capsule: core.RGBA(0xffffff, 0.94), CapsuleBorder: core.RGBA(0x000000, 0.10), CapsuleShadow: core.RGBA(0x000000, 0.18),
	}
)

// remoteTheme is the palette for cx's theme; read inside a StyleFunc or a color func, it follows a change of theme.
func remoteTheme(cx *core.Scope) remoteColors {
	if cx.Dark() {
		return remoteDark
	}
	return remoteLight
}

// remoteCursorSVG is the host's pointer: a dark arrow outlined in white, so it shows on light and dark screens alike.
var remoteCursorSVG = func() *core.SVG {
	svg, err := core.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="21" viewBox="0 0 14 21"><path d="M1.5 1.5 L1.5 17 L5.4 13.3 L8.2 19.6 L10.9 18.4 L8.1 12.3 L13.2 12.3 Z" fill="#111" stroke="#fff" stroke-width="1.4" stroke-linejoin="round"/></svg>`))
	if err != nil {
		panic(err)
	}
	return svg
}()

func remoteAreaBottom(touch bool, side core.Points) core.Points {
	if touch {
		return 0
	}
	return side
}

func st(rd *state.RemoteDesktopState) *protocol.RemoteDesktopStatus { return rd.Status.Get() }

func remotePhaseColor(c remoteColors, p string) core.Color {
	switch p {
	case state.RemoteDesktopLive:
		return c.Live
	case state.RemoteDesktopStarting:
		return c.Starting
	}
	return c.Dim
}

// remoteOptions is the menu of what the host can do for the picture and its own displays, whose cover shows on its button.
func remoteOptions(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	return motion.Menu{
		TestID:    "remote-desktop-options",
		LabelFunc: func() string { return locales.RemoteDesktopOptions(cx) },
		Align:     core.AlignEnd,
		Face: core.Dynamic(func(cx *core.Scope) core.Node {
			if rd.PrivateState.Get() == state.RemoteCovered {
				return remoteRoundFace(cx, lucide.EyeOff)
			}
			return remoteRoundFace(cx, lucide.SlidersHorizontal)
		}),
		Children: []core.Node{
			core.Show{When: func() bool { return rd.CanClip.Get() && rd.HostClip.Get() != nil }, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "remote-desktop-clip-take",
					TextFunc: func() string { return locales.RemoteDesktopClipTake(cx, app.ActiveHostName()) },
					OnSelect: rd.TakeClipboard,
				}
			}},
			core.Show{When: rd.CanClip.Get, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "remote-desktop-clip-give",
					TextFunc: func() string { return locales.RemoteDesktopClipGive(cx, app.ActiveHostName()) },
					OnSelect: rd.GiveClipboard,
				}
			}},
			core.Show{When: rd.HasSound.Get, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:          "remote-desktop-sound",
					TextFunc:        func() string { return locales.RemoteDesktopSound(cx) },
					Checked:         func() bool { return !rd.Muted.Get() },
					NoCloseOnSelect: true,
					OnSelect:        func() { _ = rd.Muted.Set(!rd.Muted.GetUntracked()) },
				}
			}},
			core.Show{When: rd.CanSharp.Get, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:          "remote-desktop-sharp",
					TextFunc:        func() string { return locales.RemoteDesktopSharp(cx) },
					Checked:         rd.Sharp.Get,
					NoCloseOnSelect: true,
					OnSelect:        func() { _ = rd.Sharp.Set(!rd.Sharp.GetUntracked()) },
				}
			}},
			core.Show{When: rd.CanSave.Get, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:          "remote-desktop-saving",
					TextFunc:        func() string { return locales.RemoteDesktopSaving(cx) },
					Checked:         rd.Saving.Get,
					NoCloseOnSelect: true,
					OnSelect:        func() { _ = rd.Saving.Set(!rd.Saving.GetUntracked()) },
				}
			}},
			core.Show{When: rd.CanPrivate.Get, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:          "remote-desktop-private",
					TextFunc:        func() string { return locales.RemoteDesktopPrivate(cx) },
					Checked:         rd.Private.Get,
					NoCloseOnSelect: true,
					OnSelect:        func() { rd.Private.Set(!rd.Private.GetUntracked()) },
				}
			}},
			core.Show{When: func() bool { return rd.PrivateState.Get() == state.RemoteCannotCover }, Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: "remote-desktop-private-error",
					Style:  core.Style{Padding: core.Edges{Left: 12, Right: 12, Top: 2, Bottom: 8}},
					Children: []core.Node{
						theme.Textf(func() string { return locales.RemoteDesktopPrivateFailed(cx) }, 12, ui.Regular, func() core.Color { return remoteTheme(cx).ErrorText }),
					},
				}
			}},
		},
	}
}

// remoteRoundButton is a top bar button: a frosted circle with an icon.
func remoteRoundButton(cx *core.Scope, testID string, icon func() *core.SVG, label func() string, press func()) core.Node {
	return core.View{
		TestID:    testID,
		Role:      core.RoleButton,
		LabelFunc: label,
		Style:     core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}},
		OnPress:   func(core.PressEvent) { press() },
		Children:  []core.Node{remoteRoundFace(cx, icon)},
	}
}

// remoteRoundFace is the look of a round button on the remote view.
func remoteRoundFace(cx *core.Scope, icon func() *core.SVG) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			c := remoteTheme(cx)
			return core.Style{Width: core.Pt(34), Height: core.Pt(34), CornerRadius: 17, Background: c.Surface, BorderWidth: 1, BorderColor: c.Hairline,
				AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Hover: &core.Style{Background: c.SurfaceHover}}
		},
		Children: []core.Node{theme.Icon(icon, 17, func() core.Color { return remoteTheme(cx).Text })},
	}
}

// remoteDock floats over the bottom of the phone's screen area: what a drag does, and the keyboard.
func remoteDock(cx *core.Scope, rd *state.RemoteDesktopState, keyboard *core.Signal[bool]) core.Node {
	// Only the chosen one says its name, so that three fit beside each other.
	segment := func(testID string, icon func() *core.SVG, text func() string, label func() string, mode state.RemoteTouch) core.Node {
		on := func() bool { return rd.Touch.Get() == mode }
		return core.View{
			TestID:    testID,
			Role:      core.RoleButton,
			LabelFunc: label,
			Selected:  on,
			Style:     core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}},
			OnPress:   func(core.PressEvent) { rd.SetTouch(mode) },
			StyleFunc: func() core.Style {
				s := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(34), Padding: core.Symmetric(0, 12), CornerRadius: 17}
				if on() {
					s.Background = remoteTheme(cx).Selected
				}
				return s
			},
			Children: []core.Node{
				theme.Icon(icon, 15, func() core.Color { return remoteTheme(cx).Text }),
				core.Show{When: on, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(text, 13, ui.Medium, func() core.Color { return remoteTheme(cx).Text })
				}},
			},
		}
	}
	return core.View{
		Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(14), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					c := remoteTheme(cx)
					return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.All(4), CornerRadius: 21, Background: c.Surface, BorderWidth: 1, BorderColor: c.Hairline,
						BackdropFilters: []core.Filter{core.Blur(24)}, Shadows: []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 20, Color: c.Shadow}}}
				},
				Children: []core.Node{
					segment("remote-desktop-scroll", lucide.MoveVertical, func() string { return locales.RemoteDesktopScroll(cx) }, func() string { return locales.RemoteDesktopModeScroll(cx) }, state.RemoteTouchScroll),
					segment("remote-desktop-drag", lucide.Hand, func() string { return locales.RemoteDesktopDrag(cx) }, func() string { return locales.RemoteDesktopModeDrag(cx) }, state.RemoteTouchDrag),
					// A device takes fingers and has no pointer.
					core.Show{When: func() bool { return !protocol.RemoteDisplay{ID: rd.DisplayID.Get()}.IsDevice() }, Then: func(cx *core.Scope) core.Node {
						return segment("remote-desktop-trackpad", lucide.MousePointer2, func() string { return locales.RemoteDesktopTrackpad(cx) }, func() string { return locales.RemoteDesktopModeTrackpad(cx) }, state.RemoteTouchPad)
					}},
					core.View{StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(1), Height: core.Pt(20), Margin: core.Edges{Left: 4, Right: 4}, Background: remoteTheme(cx).Hairline}
					}},
					core.Show{
						When: rd.CanFit,
						Then: func(cx *core.Scope) core.Node {
							return remoteDockToggle(cx, "remote-desktop-fit", lucide.Proportions, func() string { return locales.RemoteDesktopFit(cx) }, rd.Fit.Get, func() { rd.SetFit(!rd.Fit.GetUntracked()) })
						},
					},
					remoteDockToggle(cx, "remote-desktop-full", lucide.Maximize2, func() string { return locales.RemoteDesktopFull(cx) }, rd.Full.Get, func() { rd.Full.Set(true) }),
					remoteDockToggle(cx, "remote-desktop-keyboard", lucide.Keyboard, func() string { return locales.RemoteDesktopKeyboard(cx) }, keyboard.Get, func() { keyboard.Set(!keyboard.GetUntracked()) }),
				},
			},
		},
	}
}

// remoteDockToggle is an icon in the dock that turns something on and off.
func remoteDockToggle(cx *core.Scope, testID string, icon func() *core.SVG, label func() string, on func() bool, press func()) core.Node {
	return core.View{
		TestID:    testID,
		Role:      core.RoleButton,
		LabelFunc: label,
		Selected:  on,
		Style:     core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}},
		OnPress:   func(core.PressEvent) { press() },
		StyleFunc: func() core.Style {
			s := core.Style{Width: core.Pt(40), Height: core.Pt(34), CornerRadius: 17, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
			if on() {
				s.Background = remoteTheme(cx).Accent
			}
			return s
		},
		Children: []core.Node{theme.Icon(icon, 17, func() core.Color {
			c := remoteTheme(cx)
			if on() {
				return c.OnAccent
			}
			return c.Text
		})},
	}
}

func remotePhaseText(cx *core.Scope, rd *state.RemoteDesktopState) string {
	switch rd.Phase.Get() {
	case state.RemoteDesktopStarting:
		if rd.Resuming.Get() {
			return locales.RemoteDesktopReconnecting(cx)
		}
		return locales.RemoteDesktopConnecting(cx)
	case state.RemoteDesktopLive:
		live := locales.RemoteDesktopLive(cx)
		if s := rd.VideoStats.Get(); s.RTT > 0 {
			live += fmt.Sprintf(" · %d ms", max(1, s.RTT.Round(time.Millisecond).Milliseconds()))
			// A still screen sends no pictures, which is not a stall.
			if s.FPS > 0 {
				live += fmt.Sprintf(" · %d fps", s.FPS)
			}
		}
		return live
	case state.RemoteDesktopEnded:
		return locales.RemoteDesktopEnded(cx)
	}
	return ""
}

// remoteClipOffer offers what was just copied at the host, over the top of its picture.
func remoteClipOffer(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{
		Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(10), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone},
		Children: []core.Node{
			core.View{
				TestID:    "remote-desktop-clip-offer",
				Role:      core.RoleButton,
				LabelFunc: func() string { return locales.RemoteDesktopClipTake(cx, app.ActiveHostName()) },
				Style:     core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}},
				StyleFunc: func() core.Style {
					c := remoteTheme(cx)
					return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(40), Padding: core.Symmetric(0, 16), CornerRadius: 20, Background: c.Surface, BorderWidth: 1, BorderColor: c.Hairline,
						BackdropFilters: []core.Filter{core.Blur(24)}, Shadows: []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 20, Color: c.Shadow}}}
				},
				OnPress: func(core.PressEvent) { app.RemoteDesktop.TakeClipboard() },
				Children: []core.Node{
					theme.Icon(lucide.ClipboardCopy, 15, func() core.Color { return remoteTheme(cx).Text }),
					theme.Textf(func() string { return locales.RemoteDesktopClipTake(cx, app.ActiveHostName()) }, 13, ui.Medium, func() core.Color { return remoteTheme(cx).Text }),
				},
			},
		},
	}
}

// remoteStill is the last picture of a stream that broke off, faded since it is old, while the view connects again. It covers what is under it, so nothing is clicked on a picture that is not there any more.
func remoteStill(cx *core.Scope, rd *state.RemoteDesktopState, around func(full bool) core.Edges) core.Node {
	return core.View{
		TestID: "remote-desktop-still",
		StyleFunc: func() core.Style {
			inset := around(rd.Full.Get())
			return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(inset.Left), Right: core.Pt(inset.Right), Bottom: core.Pt(inset.Bottom),
				CornerRadius: 10, Overflow: core.Hidden, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: remoteTheme(cx).Background}
		},
		Children: []core.Node{
			core.Image{
				SourceFunc: rd.Still.Get,
				ResizeMode: core.Contain,
				Style:      core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Opacity: core.Alpha(0.4)},
			},
			core.View{
				StyleFunc: func() core.Style {
					c := remoteTheme(cx)
					return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(10, 16), CornerRadius: 20, Background: c.Surface, BorderWidth: 1, BorderColor: c.Hairline}
				},
				Children: []core.Node{
					ui.Spinner{Size: 16},
					theme.Textf(func() string { return locales.RemoteDesktopReconnecting(cx) }, 13, ui.Medium, func() core.Color { return remoteTheme(cx).Text }),
				},
			},
		},
	}
}

// remoteNotice is what shows while there is no picture: connecting, why it cannot start, or why it ended, with what fixes it.
func remoteNotice(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	light := func() core.Color { return remoteTheme(cx).Text }
	dim := func() core.Color { return remoteTheme(cx).Dim }
	centered := func(t core.Text) core.Text { t.Style.TextAlign = core.TextAlignCenter; return t }
	return core.View{
		TestID: "remote-desktop-notice",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 12, Padding: core.All(24)},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					return rd.Phase.Get() == state.RemoteDesktopStarting || rd.Phase.Get() == state.RemoteDesktopLive
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{AlignItems: core.AlignCenter, Gap: 14},
						Children: []core.Node{
							ui.Spinner{Size: 22},
							theme.Textf(func() string { return locales.RemoteDesktopConnecting(cx) }, 13, ui.Regular, dim),
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{AlignItems: core.AlignCenter, Gap: 10, MaxWidth: core.Pt(360)},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									c := remoteTheme(cx)
									return core.Style{Width: core.Pt(56), Height: core.Pt(56), CornerRadius: 28, Margin: core.Edges{Bottom: 6}, Background: c.Surface, BorderWidth: 1, BorderColor: c.Hairline, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
								},
								Children: []core.Node{theme.Icon(lucide.MonitorOff, 24, dim)},
							},
							centered(theme.Textf(func() string { return remoteNoticeTitle(cx, rd) }, 16, ui.Semibold, light)),
							centered(theme.Textf(rd.EndReason.Get, 13, ui.Regular, dim)),
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Margin: core.Edges{Top: 8}},
								Children: []core.Node{
									core.Show{
										When: func() bool { s := st(rd); return s != nil && s.Supported && !s.Enabled },
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{TestID: "remote-desktop-enable", TextFunc: func() string { return locales.RemoteDesktopEnable(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { rd.SetEnabled(true) }}
										},
									},
									core.Show{
										When: func() bool { return remoteNeedsGrant(st(rd)) },
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{TestID: "remote-desktop-grant", TextFunc: func() string { return locales.RemoteDesktopRequestGrant(cx) }, Size: ui.SizeSmall, OnPress: func() { rd.RequestGrant("") }}
										},
									},
									core.Show{
										When: func() bool { s := st(rd); return (s != nil && s.Supported && !s.Enabled) || remoteNeedsGrant(s) },
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{TestID: "remote-desktop-retry", TextFunc: func() string { return locales.RemoteDesktopRetry(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: rd.Start}
										},
										Else: func(cx *core.Scope) core.Node {
											return motion.Action{TestID: "remote-desktop-retry", TextFunc: func() string { return locales.RemoteDesktopRetry(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: rd.Start}
										},
									},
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

	// pad is where a finger brought the pointer, as on a trackpad, until the frames have caught up.
	pad := core.NewSignal(cx, remotePadPointer{})
	var panStart core.Point
	var panOffset core.Point
	var scrolled core.Point
	var pinchZoom float64
	var pinchAnchor [2]float64
	var wheel core.Point
	pinchFrom := func(p core.Point) {
		pinchZoom = zoom.GetUntracked()
		x, y, _ := norm(p)
		pinchAnchor = [2]float64{x, y}
	}
	// pinchTo zooms by scale since pinchFrom, with what was under its point now under p.
	pinchTo := func(scale float64, p core.Point) {
		zoom.Set(math.Max(remoteMinZoom, math.Min(remoteMaxZoom, pinchZoom*scale)))
		w, h := shownSize(false)
		offset.Set(clampOffset(core.Point{X: p.X - core.Points(pinchAnchor[0]*w), Y: p.Y - core.Points(pinchAnchor[1]*h)}))
	}
	// scrollBy scrolls what is under at so that it has followed the fingers by d in all: up shows what is further down.
	scrollBy := func(at, d core.Point, line float64) {
		lines := func(t, done core.Points) int { return int(-float64(t)/line) - int(done) }
		dx, dy := lines(d.X, scrolled.X), lines(d.Y, scrolled.Y)
		if dx == 0 && dy == 0 {
			return
		}
		scrolled.X += core.Points(dx)
		scrolled.Y += core.Points(dy)
		send(protocol.RemoteInputScroll, at, func(in *protocol.RemoteDesktopInput) { in.DX, in.DY = dx, dy })
	}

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
				pinchFrom(e.Position)
			case core.GestureChanged:
				pinchTo(float64(e.Value), e.Position)
			}
		},
		Children: []core.Node{
			core.Image{
				TestID:     "remote-desktop-frame",
				SourceFunc: rd.Frame.Get,
				StyleFunc: func() core.Style {
					w, h := shown()
					o := offset.Get()
					return core.Style{Position: core.Absolute, Left: core.Pt(o.X), Top: core.Pt(o.Y), Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h)), CornerRadius: 10}
				},
				LabelFunc: func() string { return locales.RemoteDesktopScreenLabel(cx, app.ActiveHostName()) },
			},
			// The host's pointer, which the frames do not draw: an arrow whose tip is on the pointer's spot.
			core.View{
				Children: []core.Node{core.SVGView{SVG: remoteCursorSVG, Style: core.Style{Width: core.Pt(14), Height: core.Pt(21)}}},
				StyleFunc: func() core.Style {
					c, f := rd.Cursor.Get(), rd.FrameSize.Get()
					if p := pad.Get(); p.active {
						c = core.Point{X: core.Points(p.x) * f.Width, Y: core.Points(p.y) * f.Height}
					}
					w, h := shown()
					if c.X < 0 || f.Width <= 0 {
						return core.Style{Display: core.DisplayNone}
					}
					o := offset.Get()
					x := float64(o.X) + float64(c.X)/float64(f.Width)*w
					y := float64(o.Y) + float64(c.Y)/float64(f.Height)*h
					return core.Style{Position: core.Absolute, Left: core.Pt(core.Points(x - 1.5)), Top: core.Pt(core.Points(y - 1.5)), Width: core.Pt(14), Height: core.Pt(21)}
				},
				PointerEvents: core.PointerEventsNone,
			},
		},
	}

	if touch {
		onPad := func() bool { return rd.Touch.GetUntracked() == state.RemoteTouchPad }
		var padEnds func() bool
		// atPointer does something where the pointer is, which stays there until the frames show it.
		atPointer := func(move func(p *remotePadPointer), in protocol.RemoteDesktopInput) {
			p := pad.GetUntracked()
			if f := rd.FrameSize.GetUntracked(); !p.active && f.Width > 0 && f.Height > 0 {
				c := rd.Cursor.GetUntracked()
				p = remotePadPointer{active: true, x: clamp01(float64(c.X / f.Width)), y: clamp01(float64(c.Y / f.Height))}
			}
			if move != nil {
				move(&p)
			}
			pad.Set(p)
			if padEnds != nil {
				padEnds()
			}
			padEnds = cx.AfterFunc(remotePadLead, func() { pad.Set(remotePadPointer{}) })
			in.X, in.Y = p.x, p.y
			rd.Send(in)
		}
		onePad := &remotePad{
			slide: func(dx, dy float64) {
				w, h := shownSize(false)
				if w <= 0 || h <= 0 {
					return
				}
				atPointer(func(p *remotePadPointer) {
					p.x, p.y = clamp01(p.x+dx/w), clamp01(p.y+dy/h)
					if zoom.GetUntracked() > remoteMinZoom {
						o, box := offset.GetUntracked(), area.GetUntracked()
						offset.Set(clampOffset(core.Point{
							X: o.X + keepFromEdge(o.X+core.Points(p.x*w), box.Width),
							Y: o.Y + keepFromEdge(o.Y+core.Points(p.y*h), box.Height),
						}))
					}
				}, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputMove})
			},
			click: func(clicks int) {
				atPointer(nil, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, Button: protocol.RemoteButtonLeft, Clicks: clicks})
			},
			hold: func(down bool) {
				kind := protocol.RemoteInputUp
				if down {
					kind = protocol.RemoteInputDown
					cx.PlayHaptic(core.HapticMedium)
				}
				atPointer(nil, protocol.RemoteDesktopInput{Kind: kind, Button: protocol.RemoteButtonLeft})
			},
			after: cx.AfterFunc,
		}
		view.OnPress = func(e core.PressEvent) {
			if onPad() {
				return
			}
			send(protocol.RemoteInputClick, e.Position, func(in *protocol.RemoteDesktopInput) {
				in.Button, in.Clicks = protocol.RemoteButtonLeft, max(e.Clicks, 1)
			})
		}
		view.OnLongPress = func(e core.PressEvent) {
			if onPad() {
				return
			}
			send(protocol.RemoteInputClick, e.Position, func(in *protocol.RemoteDesktopInput) { in.Button, in.Clicks = protocol.RemoteButtonRight, 1 })
		}
		// Two fingers zoom or scroll, never both, so they are read from the touches rather than from a pinch.
		view.OnPinch = nil
		zooming := false
		fingers := &remoteFingers{
			zoom: func(scale float64, from, to core.Point) {
				if !zooming {
					zooming = true
					pinchFrom(from)
				}
				pinchTo(scale, to)
			},
			// A zoomed picture shows less of the host, so the same way over it is a shorter one there.
			scroll: func(from, d core.Point) {
				if p := pad.GetUntracked(); onPad() {
					// The wheel turns what is under the pointer.
					w, h := shownSize(false)
					o, c, f := offset.GetUntracked(), rd.Cursor.GetUntracked(), rd.FrameSize.GetUntracked()
					if !p.active && f.Width > 0 && f.Height > 0 {
						p.x, p.y = float64(c.X/f.Width), float64(c.Y/f.Height)
					}
					from = core.Point{X: o.X + core.Points(p.x*w), Y: o.Y + core.Points(p.y*h)}
				}
				scrollBy(from, d, remoteTouchLine*zoom.GetUntracked())
			},
		}
		// panning is whether the pan in progress is one finger's; holding whether it holds the button down.
		var panning, holding bool
		release := func(p core.Point) {
			if holding {
				holding = false
				send(protocol.RemoteInputUp, p, func(in *protocol.RemoteDesktopInput) { in.Button = protocol.RemoteButtonLeft })
			}
		}
		view.OnTouch = func(e core.TouchEvent) {
			before, still := fingers.two(), fingers.mode == remoteTwoStill
			fingers.handle(e)
			if onPad() {
				onePad.handle(e, fingers.two())
				if still && fingers.mode != remoteTwoStill && e.Phase == core.TouchEnd {
					atPointer(nil, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, Button: protocol.RemoteButtonRight, Clicks: 1})
				}
			}
			if fingers.two() && !before {
				zooming, panning, scrolled = false, false, core.Point{}
				release(fingers.from)
			}
		}
		view.OnPan = func(e core.PanEvent) {
			if e.Phase == core.GestureBegan {
				panning = !fingers.two() && !onPad()
			}
			if !panning {
				return
			}
			start := core.Point{X: e.Position.X - e.Translation.X, Y: e.Position.Y - e.Translation.Y}
			switch {
			case rd.Touch.GetUntracked() == state.RemoteTouchDrag:
				switch e.Phase {
				case core.GestureBegan:
					holding = true
					send(protocol.RemoteInputDown, start, func(in *protocol.RemoteDesktopInput) { in.Button = protocol.RemoteButtonLeft })
					send(protocol.RemoteInputMove, e.Position, nil)
				case core.GestureChanged:
					send(protocol.RemoteInputMove, e.Position, nil)
				case core.GestureEnded, core.GestureCancelled:
					release(e.Position)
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
				scrollBy(panStart, e.Translation, remoteTouchLine)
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
	view.OnWheel = func(e core.WheelEvent) bool {
		wheel.X += e.Delta.X
		wheel.Y += e.Delta.Y
		dx, dy := int(float64(wheel.X)/remoteWheelLine), int(float64(wheel.Y)/remoteWheelLine)
		if dx == 0 && dy == 0 {
			return true
		}
		wheel.X -= core.Points(float64(dx) * remoteWheelLine)
		wheel.Y -= core.Points(float64(dy) * remoteWheelLine)
		send(protocol.RemoteInputScroll, e.Position, func(in *protocol.RemoteDesktopInput) { in.DX, in.DY = dx, dy })
		return true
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

// RemoteControlNotice tells the host's user, in the app's window, that their computer is being controlled, by whom, and ends it, where RemoteControlDot cannot float over the screen.
func RemoteControlNotice(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	dot := RemoteControlDotAvailable(cx)
	return core.Show{
		When: func() bool { return !dot && len(rd.ControlledBy()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "remote-control-notice",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Edges{Top: 7, Bottom: 7, Left: 14, Right: 8}, Background: core.RGB(0xc2410c)},
				Children: []core.Node{
					theme.Icon(lucide.ScreenShare, 16, func() core.Color { return core.RGB(0xffffff) }),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
						Children: []core.Node{
							theme.Textf(func() string { return remoteControlledText(cx, rd.ControlledBy()) }, 12.5, ui.Semibold, func() core.Color { return core.RGB(0xffffff) }),
						},
					},
					core.View{
						TestID:    "remote-control-disconnect",
						Role:      core.RoleButton,
						LabelFunc: func() string { return locales.RemoteDesktopDisconnect(cx) },
						OnPress:   func(core.PressEvent) { rd.StopAll() },
						Style: core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}, Height: core.Pt(26), Padding: core.Edges{Left: 14, Right: 14}, CornerRadius: 13, Background: core.RGB(0xffffff), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
							Hover: &core.Style{Background: core.RGB(0xffedd5)}},
						Children: []core.Node{theme.Textf(func() string { return locales.RemoteDesktopDisconnect(cx) }, 12.5, ui.Semibold, func() core.Color { return core.RGB(0xc2410c) })},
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
