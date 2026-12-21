package shell

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func orb(id string, icon func() *core.SVG, name func() string, size core.Points, hot bool, action func()) core.Node {
	color, bg := ivory, core.RGBA(0x102039, .76)
	if hot {
		color, bg = ink, amber()
	}
	return motion.Button{TestID: id, LabelFunc: name, Tooltip: core.Text{ContentFunc: name}, OnPress: func(core.PressEvent) { action() }, Style: core.Style{
		Width: core.Pt(size), Height: core.Pt(size), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: size / 2, BorderWidth: 2, BorderColor: ivory(), Background: bg, Hover: &core.Style{Opacity: core.Alpha(.82)},
	}, Children: []core.Node{ui.Icon(icon, size*.45, color)}}
}

// A phone and a desktop share these host reports. Surface the next pending
// review without interrupting walking, conversation or a draft.
func (j *journey) pendingReport(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		for _, item := range j.party.game.Items() {
			if item.Status != protocol.BotItemNeedsYou || item.Studio == nil || item.Studio.Phase != "review" {
				continue
			}
			return badge("sky-report", lucide.MailOpen, func() string { return locales.SkyReport(cx) }, true, func() {
				j.travel(state.NavFleet)
				j.party.report.Set(item.ID)
				j.stamp(place(state.NavFleet).room)
				j.speaking.Set(0)
			})
		}
		return core.View{}
	})
}

func (j *journey) hud(cx *core.Scope, room func() location, cast func() []visitor, talk func(int)) core.Node {
	p := j.party
	return core.View{TestID: "campus", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), PointerEvents: core.PointerEventsBoxNone, Overflow: core.Hidden}, StyleFunc: func() core.Style {
		return core.Style{Margin: core.Edges{Top: max(0, cx.Env().TitleBar().Top-12)}}
	}, Children: []core.Node{
		core.Show{When: p.atlas.Get, Then: j.atlas, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return j.speaking.Get() >= 0 }, Then: func(cx *core.Scope) core.Node { return j.dialogue(cx, cast) }, Else: func(cx *core.Scope) core.Node {
				return core.View{TestID: "campus-map", Style: core.Style{FlexGrow: 1, PointerEvents: core.PointerEventsBoxNone}, Children: []core.Node{
					core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(22), Top: core.Pt(21), Direction: core.Row, Gap: 14, AlignItems: core.AlignCenter}, Children: []core.Node{
						motion.Button{TestID: "sky-compass", LabelFunc: func() string { return locales.SkyOpen(cx) }, OnPress: func(core.PressEvent) { p.atlas.Set(true) }, Style: core.Style{Padding: core.All(5), BorderWidth: 2, BorderColor: ivory(), CornerRadius: 60, Background: veil}, Children: []core.Node{
							core.Canvas{Style: core.Style{Width: core.Pt(90), Height: core.Pt(90)}, Draw: func(d *core.Drawing, size core.Size) {
								d.SetFillColor(core.RGB(0x14283f)).BeginPath().RoundRect(0, 0, 90, 90, 45).Fill()
								for i := 0; i < 48; i++ {
									d.Save().Translate(45, 45).Rotate(float32(i) * math.Pi / 24)
									d.SetFillColor(amber()).FillRect(-.55, -44, 1.1, 4).Restore()
								}
								for i := 0; i < 8; i++ {
									length := float32(28)
									if i%2 != 0 {
										length = 18
									}
									d.Save().Translate(45, 45).Rotate(float32(i) * math.Pi / 4)
									d.SetFillColor(amber()).BeginPath().MoveTo(0, -length).LineTo(5, -5).LineTo(0, 0).Fill()
									d.SetFillColor(ivory()).BeginPath().MoveTo(0, -length).LineTo(-5, -5).LineTo(0, 0).Fill().Restore()
								}
								for i := 0; i < 8; i++ {
									a := float64(i) * math.Pi / 4
									c := ivory()
									if room().room == campus[i].room {
										c = amber()
									}
									d.Save().Translate(45+float32(math.Sin(a))*35, 45-float32(math.Cos(a))*35).Rotate(.785)
									d.SetFillColor(ocean).FillRect(-5, -5, 10, 10).SetFillColor(c).FillRect(-3, -3, 6, 6).Restore()
								}
								d.Save().Translate(45, 45).Rotate(.785).SetFillColor(ocean).FillRect(-8, -8, 16, 16).SetFillColor(amber()).FillRect(-5, -5, 10, 10).Restore()
							}},
						}},
						core.View{Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, Style: core.Style{Padding: core.Symmetric(8, 14), Background: core.RGBA(0x11243a, .75), Gap: 3, CornerRadius: 12}, Children: []core.Node{
							ui.Textf(func() string { return room().title(cx) }, 18, ui.Semibold, ivory),
							ui.Textf(func() string { return fmt.Sprintf("Lv.%d   ✦  %d / 7", 1+j.xp()/300, len(p.stars.Get())) }, 13, ui.Medium, amber),
						}},
					}},
					core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(20), Top: core.Pt(22), Direction: core.Row, Gap: 12}, Children: []core.Node{
						j.pendingReport(cx), j.gearKey("sky-pack", 42),
						orb("campus-search", lucide.Search, func() string { return locales.SearchEverywhere(cx) }, 42, false, func() { j.app.CommandOpen.Set(true) }),
						orb("campus-journal", lucide.Hammer, func() string { return locales.SkyTools(cx) }, 42, false, func() { j.desk(room().nav) }),
					}},
					core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(20), Top: core.Pt(78)}, Children: []core.Node{j.hotbar(cx)}}, motion.Button{TestID: "track-mission", LabelFunc: func() string { s, _ := j.contract(); return s }, OnPress: func(core.PressEvent) {
						_, dest := j.contract()
						if room().nav == dest {
							p.approach.Update(func(i int) int { return i + 1 })
						} else {
							j.travel(dest)
						}
					}, Style: core.Style{Position: core.Absolute, Left: core.Pt(24), Top: core.Pt(143), MaxWidth: core.Pct(38), Gap: 6, Background: core.RGBA(0x102039, .75), Borders: core.Edges{Left: 3}, BorderColors: core.EdgeColors{Left: amber()}, Padding: core.Symmetric(10, 14)}, Children: []core.Node{
						ui.Textf(func() string { return "◆   " + locales.SkyContract(cx) }, 14, ui.Semibold, amber),
						core.Text{ContentFunc: func() string { s, _ := j.contract(); return s + "   ›" }, MaxLines: 2, Style: core.Style{FontSize: 14, Color: ivory()}},
						ui.Textf(func() string {
							if len(p.stars.Get()) == 7 {
								return locales.SkyHatched(cx)
							}
							return fmt.Sprintf("✦   %s   %d / 7", locales.SkyQuest(cx), len(p.stars.Get()))
						}, 12, ui.Medium, mint),
					}},
					core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(24), Bottom: core.Pt(22), Gap: 8, Background: core.RGBA(0x102039, .72), CornerRadius: 18, Padding: core.Symmetric(10, 16)}, Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, Gap: 10, AlignItems: core.AlignCenter}, Children: []core.Node{
							motion.Portrait("ceo", 34), ui.Textf(func() string { return fmt.Sprintf("CEO    Lv.%d       %d XP", 1+j.xp()/300, j.xp()) }, 14, ui.Semibold, ivory),
						}},
						core.View{Style: core.Style{Height: core.Pt(5), CornerRadius: 4, Background: core.RGBA(0xffffff, .22)}, Children: []core.Node{
							core.View{StyleFunc: func() core.Style {
								return core.Style{Width: core.Pct(float32(j.xp()%300) / 3), Height: core.Pt(5), CornerRadius: 4, Background: mint()}
							}},
						}},
						core.Show{When: func() bool { return cx.Env().Window().Width > 900 }, Then: func(*core.Scope) core.Node {
							return ui.Textf(func() string { return locales.SkyWalk(cx) }, 12, ui.Regular, ivory)
						}},
					}},
					core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(34), Bottom: core.Pt(28), Direction: core.Row, Gap: 18, AlignItems: core.AlignCenter}, Children: []core.Node{
						orb("sky-jump", lucide.ChevronUp, func() string { return locales.SkyJump(cx) }, 50, false, func() { p.jump.Update(func(i int) int { return i + 1 }) }),
						core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
							orb("campus-talk", lucide.MessageCircle, func() string { return room().guide + " · " + locales.CampusTalk(cx) }, 76, true, func() { talk(0) }),
							core.View{Style: core.Style{Padding: core.Symmetric(4, 10), Background: veil, CornerRadius: 13}, Children: []core.Node{ui.Textf(func() string { return "F   " + locales.CampusTalk(cx) }, 13, ui.Medium, ivory)}},
						}},
					}},
				}}
			}}
		}},
	}}
}

// The host can send a reply and a broadcast for the same report during
// one tap. Keep unchanged buttons mounted across those updates. A different
// action gets a fresh button, even when it occupies the same slot.
func dialogueChoices(prefix string, actor func() visitor, style core.Style) core.Node {
	type option struct {
		slot int
		choice
	}
	options := func() []option {
		choices := actor().choices
		out := make([]option, len(choices))
		for i, c := range choices {
			out[i] = option{i, c}
		}
		return out
	}
	key := func(o option) string { return fmt.Sprintf("%d:%s", o.slot, o.title) }
	return core.View{Style: style, Children: []core.Node{
		core.Each(options, key, func(cx *core.Scope, get func() option, _ func() int) core.Node {
			o := get()
			return badge(fmt.Sprintf("%s%d", prefix, o.slot), o.icon, func() string { return get().title }, o.slot == 0, func() { get().act() })
		}),
	}}
}

func (j *journey) dialogue(cx *core.Scope, cast func() []visitor) core.Node {
	p := j.party
	close := func() { p.writing.Set(false); j.speaking.Set(-1) }
	actor := func() visitor {
		team := cast()
		i := j.speaking.Get()
		if i < 0 || i >= len(team) {
			return team[0]
		}
		return team[i]
	}
	return core.View{TestID: "campus-dialogue", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Symmetric(22, 28), Gap: 12, AlignItems: core.AlignCenter, Gradients: []core.Gradient{core.LinearGradient(180, core.Transparent, core.Transparent, core.Transparent, core.RGBA(0x081429, .04), core.RGBA(0x081429, .80), core.RGBA(0x081429, .98))}}, Children: []core.Node{
		core.View{Style: core.Style{AlignSelf: core.AlignEnd}, Children: []core.Node{
			orb("campus-dismiss", lucide.X, func() string { return locales.ActionClose(cx) }, 40, false, close),
		}},
		core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}},
		core.View{Style: core.Style{Width: core.Pct(94), MaxWidth: core.Pt(940), MaxHeight: core.Pct(78), Gap: 13, Padding: core.Symmetric(12, 6)}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 16}, Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pct(22), Height: core.Pt(1), Gradients: []core.Gradient{core.LinearGradient(90, core.Transparent, amber())}}},
				ui.Textf(func() string { return "✦     " + actor().name + "     ✦" }, 23, ui.Semibold, amber),
				core.View{Style: core.Style{Width: core.Pct(22), Height: core.Pt(1), Gradients: []core.Gradient{core.LinearGradient(90, amber(), core.Transparent)}}},
			}},
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(155), MinHeight: core.Pt(22), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return actor().line }, Style: core.Style{FontSize: 18, TextAlign: core.TextAlignCenter, Color: ivory()}},
			}},
			core.Show{When: p.writing.Get, Then: j.scroll, Else: func(cx *core.Scope) core.Node {
				return dialogueChoices("campus-action-", actor, core.Style{Direction: core.Row, Gap: 12, Wrap: core.Wrap, JustifyContent: core.JustifyCenter})
			}},
		}},
	}}
}

// The atlas is a separate mode, so no navigation strip covers the walkable floor.
func (j *journey) atlas(cx *core.Scope) core.Node {
	p := j.party
	var nodes []core.Node
	for i, d := range campus {
		a := float64(i) * math.Pi / 4
		x, y := float32(50+32*math.Sin(a)), float32(50-37*math.Cos(a))
		active := d.nav == j.here.GetUntracked()
		nodes = append(nodes, core.View{Style: core.Style{Position: core.Absolute, Left: core.Pct(x - 12), Top: core.Pct(y - 6), Width: core.Pct(24), AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
			badge("travel-"+d.room, j.icon(d), func() string {
				if slices.Contains(p.stars.Get(), d.room) {
					return "✦ " + d.title(cx)
				}
				return d.title(cx)
			}, active, func() { j.travel(d.nav) }),
		}})
	}
	return core.View{TestID: "sky-atlas", Style: core.Style{FlexGrow: 1, Background: core.RGBA(0x091c35, .92), AlignItems: core.AlignCenter, Padding: core.All(18)}, Children: []core.Node{
		motion.Backdrop("harbor", core.RGBA(0x0d1733, .84), core.RGBA(0x0a1a37, .67), core.RGBA(0x071024, .94)),
		core.View{Style: core.Style{Direction: core.Row, Width: core.Pct(100), AlignItems: core.AlignCenter, Gap: 14}, Children: []core.Node{
			ui.Icon(lucide.Compass, 28, amber), ui.Textf(func() string { return locales.CampusMap(cx) }, 23, ui.Semibold, ivory),
			core.View{Style: core.Style{FlexGrow: 1}}, ui.Textf(j.progress, 13, ui.Medium, mint),
			badge("travel-city", lucide.BuildingComplex, func() string { return locales.CityTitle(cx) }, false, func() {
				p.atlas.Set(false)
				j.outing.Set(downtown)
			}),
			badge("travel-beach", lucide.TreePalm, func() string { return locales.BeachTitle(cx) }, false, func() {
				p.atlas.Set(false)
				j.outing.Set(coast)
			}),
			orb("atlas-close", lucide.X, func() string { return locales.ActionClose(cx) }, 40, false, func() { p.atlas.Set(false) }),
		}},
		core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(1150), FlexGrow: 1, MinHeight: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: append([]core.Node{
			core.Canvas{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}, Draw: func(d *core.Drawing, size core.Size) {
				w, h := float32(size.Width), float32(size.Height)
				for i := 0; i < 320; i++ {
					a := float64(i) * math.Pi / 160
					x, y := w*(.5+.32*float32(math.Sin(a))), h*(.5-.37*float32(math.Cos(a)))
					d.SetFillColor(core.RGBA(0xffdd8e, .60)).FillRect(x, y, 2, 2)
					d.SetFillColor(core.RGBA(0xffffff, .33)).FillRect(float32((i*193)%997)*w/997, float32((i*71)%337)*h/337, 1.4, 1.4)
				}
			}},
			core.View{Style: core.Style{Width: core.Pct(34), AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				ui.Icon(lucide.Sparkles, 30, amber), ui.Textf(func() string { return fmt.Sprintf("%s  %d / 7", locales.SkyQuest(cx), len(p.stars.Get())) }, 15, ui.Semibold, amber),
				core.Text{ContentFunc: func() string {
					if len(p.stars.Get()) == 7 {
						return locales.SkyHatched(cx)
					}
					return locales.SkyFind(cx)
				}, MaxLines: 3, Style: core.Style{TextAlign: core.TextAlignCenter, Color: ivory(), FontSize: 13}},
			}},
		}, nodes...)},
	}}
}
