package shell

import (
	_ "embed"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/city"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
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
	}, Children: []core.Node{theme.Icon(icon, size*.45, color)}}
}

// A phone and a desktop share these host reports. Surface the next pending
// review without interrupting walking, conversation or a draft.
func (j *journey) pendingReport(cx *core.Scope) core.Node {
	pendingID := core.NewMemo(cx, func() string {
		for _, item := range j.party.game.Items() {
			if item.Status == protocol.BotItemNeedsYou && item.Studio != nil && item.Studio.Phase == "review" {
				return item.ID
			}
		}
		return ""
	})
	return core.Show{
		When: func() bool { return pendingID.Get() != "" },
		Then: func(cx *core.Scope) core.Node {
			return badge("sky-report", lucide.MailOpen, func() string { return locales.SkyReport(cx) }, true, func() {
				id := core.Untracked(cx, pendingID.Get)
				if id == "" {
					return
				}
				j.travel(state.NavFleet)
				j.party.report.Set(id)
				j.stamp(place(state.NavFleet).room)
				j.speaking.Set(0)
			})
		},
	}
}

// Walking and atlas travel share district names. The office has a separate entrance on the atlas.
func (j *journey) walkLinks(cx *core.Scope, room func() location) core.Node {
	type walkLayout struct {
		room string
		tier int // 0: <780, 1: <980, 2: <1140, 3: >=1140
	}
	layout := core.NewMemo(cx, func() walkLayout {
		w := cx.Env().Window().Width
		tier := 3
		switch {
		case w < 780:
			tier = 0
		case w < 980:
			tier = 1
		case w < 1140:
			tier = 2
		}
		return walkLayout{room: room().room, tier: tier}
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		l := layout.Get()
		var links []core.Node
		for _, dir := range []int{-1, 1} {
			next := studio.CampusNeighbor(l.room, dir)
			for _, d := range campus {
				if d.room != next {
					continue
				}
				id, icon := "west", lucide.ArrowLeft
				if dir > 0 {
					id, icon = "east", lucide.ArrowRight
				}
				label := func() string { return d.title(cx) }
				title := core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightMedium, Color: ivory(), FlexShrink: core.Shrink(1)}}
				items := []core.Node{theme.Icon(icon, 16, amber)}
				if l.tier >= 1 {
					items = append(items, title)
				}
				if dir > 0 {
					slices.Reverse(items)
				}
				links = append(links, motion.Button{TestID: "walk-" + id, LabelFunc: label, OnPress: func(core.PressEvent) { j.party.walk.Update(func(n int) int { return n + dir }) },
					Style: core.Style{Direction: core.Row, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), AlignItems: core.AlignCenter, Gap: 9, Padding: core.Symmetric(12, 16), CornerRadius: 22, Background: veil, Hover: &core.Style{Background: core.RGBA(0x1c344f, .96)}}, Children: items})
			}
		}
		if l.room == "plaza" {
			gate := func(id string, icon func() *core.SVG, label func(*core.Scope) string, dir int) core.Node {
				name := func() string { return label(cx) }
				enter := func() { j.party.gate.Update(func(n int) int { return n + dir }) }
				if l.tier < 3 {
					return orb(id, icon, name, 40, false, enter)
				}
				return badge(id, icon, name, false, enter)
			}
			gates := []core.Node{
				gate("walk-studio", lucide.DoorOpen, locales.CampusStudio, -1),
				gate("walk-city", lucide.TramFront, locales.CityTitle, 1),
			}
			if l.tier == 0 {
				return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(82), Left: core.Pt(300), Right: core.Pt(178), AlignItems: core.AlignCenter, Gap: 8, PointerEvents: core.PointerEventsBoxNone}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: links},
					core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: gates},
				}}
			}
			links = slices.Insert(links, 1, gates...)
		}
		// Reserve space for the compass and report. On narrow windows use the row next to the equipment slots.
		top, right := core.Points(24), core.Points(300)
		if l.tier <= 1 {
			top, right = 82, 178
		}
		return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(300), Right: core.Pt(right), Top: core.Pt(top), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Gap: 10, MaxWidth: core.Pct(100), PointerEvents: core.PointerEventsBoxNone}, Children: links},
		}}
	})
}

var compassTickSinCos = func() (pts [48][2]float32) {
	for i := range pts {
		a := float64(i) * math.Pi / 24
		s, c := math.Sincos(a)
		pts[i] = [2]float32{float32(s), float32(c)}
	}
	return pts
}()

var compassDirSinCos = func() (pts [8][2]float32) {
	for i := range pts {
		a := float64(i) * math.Pi / 4
		s, c := math.Sincos(a)
		pts[i] = [2]float32{float32(s), float32(c)}
	}
	return pts
}()

func drawCompass(d *core.Drawing, activeRoom string) {
	const (
		cx, cy = float32(45), float32(45)
		sqrt2  = float32(math.Sqrt2)
	)
	amb, ivo := amber(), ivory()
	d.SetFillColor(core.RGB(0x14283f)).BeginPath().RoundRect(0, 0, 90, 90, 45).Fill()
	// Batch all 48 rim ticks into one path without 48 Save/Rotate/Restore ops.
	d.SetFillColor(amb).BeginPath()
	for _, sc := range compassTickSinCos {
		s, c := sc[0], sc[1]
		// Local rect (-.55, -44) to (.55, -40) rotated by angle (sin=s, cos=c) around (45, 45).
		x00, y00 := cx-.55*c+44*s, cy-.55*s-44*c
		x10, y10 := cx+.55*c+44*s, cy+.55*s-44*c
		x11, y11 := cx+.55*c+40*s, cy+.55*s-40*c
		x01, y01 := cx-.55*c+40*s, cy-.55*s-40*c
		d.MoveTo(x00, y00).LineTo(x10, y10).LineTo(x11, y11).LineTo(x01, y01).ClosePath()
	}
	d.Fill()
	// Batch the 8 amber halves and 8 ivory halves of the compass star.
	d.SetFillColor(amb).BeginPath()
	for i, sc := range compassDirSinCos {
		s, c := sc[0], sc[1]
		length := float32(28)
		if i%2 != 0 {
			length = 18
		}
		d.MoveTo(cx+length*s, cy-length*c).LineTo(cx+5*c+5*s, cy+5*s-5*c).LineTo(cx, cy).ClosePath()
	}
	d.Fill()
	d.SetFillColor(ivo).BeginPath()
	for i, sc := range compassDirSinCos {
		s, c := sc[0], sc[1]
		length := float32(28)
		if i%2 != 0 {
			length = 18
		}
		d.MoveTo(cx+length*s, cy-length*c).LineTo(cx-5*c+5*s, cy-5*s-5*c).LineTo(cx, cy).ClosePath()
	}
	d.Fill()
	// Batch the 8 outer ocean diamonds, then the 7 ivory + 1 amber inner diamonds.
	const rOut, rIn = float32(5) * sqrt2, float32(3) * sqrt2
	d.SetFillColor(ocean).BeginPath()
	for _, sc := range compassDirSinCos {
		px, py := cx+sc[0]*35, cy-sc[1]*35
		d.MoveTo(px, py-rOut).LineTo(px+rOut, py).LineTo(px, py+rOut).LineTo(px-rOut, py).ClosePath()
	}
	d.Fill()
	activeIdx := -1
	d.SetFillColor(ivo).BeginPath()
	for i, sc := range compassDirSinCos {
		if activeRoom == campus[i].room {
			activeIdx = i
			continue
		}
		px, py := cx+sc[0]*35, cy-sc[1]*35
		d.MoveTo(px, py-rIn).LineTo(px+rIn, py).LineTo(px, py+rIn).LineTo(px-rIn, py).ClosePath()
	}
	d.Fill()
	if activeIdx >= 0 {
		sc := compassDirSinCos[activeIdx]
		px, py := cx+sc[0]*35, cy-sc[1]*35
		d.SetFillColor(amb).BeginPath().MoveTo(px, py-rIn).LineTo(px+rIn, py).LineTo(px, py+rIn).LineTo(px-rIn, py).ClosePath().Fill()
	}
	// Center ocean + amber diamond.
	const cOut, cIn = float32(8) * sqrt2, float32(5) * sqrt2
	d.SetFillColor(ocean).BeginPath().MoveTo(cx, cy-cOut).LineTo(cx+cOut, cy).LineTo(cx, cy+cOut).LineTo(cx-cOut, cy).ClosePath().Fill()
	d.SetFillColor(amb).BeginPath().MoveTo(cx, cy-cIn).LineTo(cx+cIn, cy).LineTo(cx, cy+cIn).LineTo(cx-cIn, cy).ClosePath().Fill()
}

func (j *journey) hud(cx *core.Scope, room func() location, cast func() []visitor, talk func(int)) core.Node {
	p := j.party
	wideHUD := core.NewMemo(cx, func() bool { return cx.Env().Window().Width > 900 })
	return core.View{TestID: "campus", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), PointerEvents: core.PointerEventsBoxNone, Overflow: core.Hidden}, StyleFunc: func() core.Style {
		return core.Style{Margin: core.Edges{Top: max(0, cx.Env().TitleBar().Top-12)}}
	}, Children: []core.Node{
		core.Show{When: p.atlas.Get, Then: j.atlas, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return j.speaking.Get() >= 0 }, Then: func(cx *core.Scope) core.Node { return j.dialogue(cx, cast) }, Else: func(cx *core.Scope) core.Node {
				return core.View{TestID: "campus-map", Style: core.Style{FlexGrow: 1, PointerEvents: core.PointerEventsBoxNone}, Children: []core.Node{
					j.walkLinks(cx, room),
					core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(22), Top: core.Pt(21), Direction: core.Row, Gap: 14, AlignItems: core.AlignCenter}, Children: []core.Node{
						motion.Button{TestID: "sky-compass", LabelFunc: func() string { return locales.SkyOpen(cx) }, OnPress: func(core.PressEvent) { p.atlas.Set(true) }, Style: core.Style{Padding: core.All(5), BorderWidth: 2, BorderColor: ivory(), CornerRadius: 60, Background: veil}, Children: []core.Node{
							core.Canvas{Style: core.Style{Width: core.Pt(90), Height: core.Pt(90)}, Draw: func(d *core.Drawing, size core.Size) {
								drawCompass(d, room().room)
							}},
						}},
						core.View{Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, Style: core.Style{Padding: core.Symmetric(8, 14), Background: core.RGBA(0x11243a, .75), Gap: 3, CornerRadius: 12}, Children: []core.Node{
							theme.Textf(func() string { return room().title(cx) }, 18, ui.Semibold, ivory),
							theme.Textf(func() string { return fmt.Sprintf("Lv.%d   ✦  %d / 7", 1+j.xp()/300, len(p.stars.Get())) }, 13, ui.Medium, amber),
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
						theme.Textf(func() string { return "◆   " + locales.SkyContract(cx) }, 14, ui.Semibold, amber),
						core.Text{ContentFunc: func() string { s, _ := j.contract(); return s + "   ›" }, MaxLines: 2, Style: core.Style{FontSize: 14, Color: ivory()}},
						theme.Textf(func() string {
							if len(p.stars.Get()) == 7 {
								return locales.SkyHatched(cx)
							}
							return fmt.Sprintf("✦   %s   %d / 7", locales.SkyQuest(cx), len(p.stars.Get()))
						}, 12, ui.Medium, mint),
					}},
					core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(24), Bottom: core.Pt(22), Gap: 8, Background: core.RGBA(0x102039, .72), CornerRadius: 18, Padding: core.Symmetric(10, 16)}, Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, Gap: 10, AlignItems: core.AlignCenter}, Children: []core.Node{
							motion.Portrait("ceo", 34), theme.Textf(func() string { return fmt.Sprintf("CEO    Lv.%d       %d XP", 1+j.xp()/300, j.xp()) }, 14, ui.Semibold, ivory),
						}},
						core.View{Style: core.Style{Height: core.Pt(5), CornerRadius: 4, Background: core.RGBA(0xffffff, .22)}, Children: []core.Node{
							core.View{StyleFunc: func() core.Style {
								return core.Style{Width: core.Pct(float32(j.xp()%300) / 3), Height: core.Pt(5), CornerRadius: 4, Background: mint()}
							}},
						}},
						core.Show{When: wideHUD.Get, Then: func(*core.Scope) core.Node {
							return theme.Textf(func() string { return locales.SkyWalk(cx) }, 12, ui.Regular, ivory)
						}},
					}},
					core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(34), Bottom: core.Pt(28), Direction: core.Row, Gap: 18, AlignItems: core.AlignCenter}, Children: []core.Node{
						orb("sky-jump", lucide.ChevronUp, func() string { return locales.SkyJump(cx) }, 50, false, func() { p.jump.Update(func(i int) int { return i + 1 }) }),
						core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
							orb("campus-talk", lucide.MessageCircle, func() string { return room().guide + " · " + locales.CampusTalk(cx) }, 76, true, func() { talk(0) }),
							core.View{Style: core.Style{Padding: core.Symmetric(4, 10), Background: veil, CornerRadius: 13}, Children: []core.Node{theme.Textf(func() string { return "F   " + locales.CampusTalk(cx) }, 13, ui.Medium, ivory)}},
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
				theme.Textf(func() string { return "✦     " + actor().name + "     ✦" }, 23, ui.Semibold, amber),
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

var cityCover = city.Cover

//go:embed destinations/beach.jpg
var beachCover []byte

func destinationCover(cx *core.Scope, id string, title func(*core.Scope) string, data []byte, height core.Points, open func()) core.Node {
	label := func() string { return title(cx) }
	fill := core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Width: core.Pct(100), Height: core.Pct(100), PointerEvents: core.PointerEventsNone}
	pad, size := core.Points(25), core.Points(35)
	if height < 240 {
		pad, size = 16, 25
	}
	if height < 164 {
		pad, size = 10, 18
	}
	return motion.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { open() }, Style: core.Style{
		FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Height: core.Pt(height), JustifyContent: core.JustifyEnd, Overflow: core.Hidden, CornerRadius: 18, Background: core.RGB(0x172539), Hover: &core.Style{Opacity: core.Alpha(.85)},
	}, Children: []core.Node{
		core.Image{Source: core.ImageSource{Data: data}, ResizeMode: core.Cover, Style: fill},
		core.View{Style: fill.Merge(core.Style{Gradients: []core.Gradient{core.LinearGradient(180, core.Transparent, core.Transparent, core.RGBA(0x050d16, .10), core.RGBA(0x050d16, .83))}})},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.All(pad), Gap: 8, PointerEvents: core.PointerEventsNone}, Children: []core.Node{
			core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: size, FontWeight: core.FontWeightSemibold, Color: ivory(), FlexGrow: 1, FlexShrink: core.Shrink(1)}},
			core.View{Style: core.Style{Width: core.Pt(size + 10), Height: core.Pt(size + 10), CornerRadius: (size + 10) / 2, Background: core.RGBA(0xffffff, .15), BorderWidth: 1, BorderColor: core.RGBA(0xffffff, .45), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(lucide.ArrowUpRight, size*.67, ivory)}},
		}},
	}}
}

func (j *journey) atlasPlace(cx *core.Scope, d location, height core.Points) core.Node {
	fg, bg, border := ivory, core.RGB(0x162230), core.RGB(0x253545)
	if d.nav == j.here.Get() {
		fg, bg, border = amber, core.RGB(0x2a2926), core.RGBA(0xffd889, .72)
	}
	items := []core.Node{
		theme.Icon(j.icon(d), 19, fg),
		core.Text{ContentFunc: func() string { return d.title(cx) }, MaxLines: 2, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightMedium, Color: fg(), FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
	}
	label := func() string {
		if slices.Contains(j.party.stars.Get(), d.room) {
			return "✦ " + d.title(cx)
		}
		return d.title(cx)
	}
	if slices.Contains(j.party.stars.Get(), d.room) {
		items = append(items, theme.Icon(lucide.Star, 16, amber))
	} else if slices.Contains(j.visited.Get(), d.room) {
		items = append(items, theme.Icon(lucide.Check, 16, mint))
	}
	return motion.Button{TestID: "travel-" + d.room, LabelFunc: label, OnPress: func(core.PressEvent) { j.travel(d.nav) }, Style: core.Style{
		Direction: core.Row, FlexBasis: core.Pt(0), FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(height), AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(0, 16),
		Background: bg, BorderColor: border, BorderWidth: 1, CornerRadius: 12, Hover: &core.Style{BorderColor: amber(), Background: core.RGB(0x243344)},
	}, Children: items}
}

// The atlas uses still covers so switching destinations never mounts two GPU scenes at once.
func (j *journey) atlas(cx *core.Scope) core.Node {
	p := j.party
	return core.Dynamic(func(cx *core.Scope) core.Node {
		win := cx.Env().Window()
		columns := 4
		pad, gap := core.Points(36), core.Points(20)
		if win.Width < 940 {
			columns, pad, gap = 2, 20, 12
		}
		if win.Height < 700 {
			pad, gap = 18, 12
		}
		rows := (len(campus) + columns - 1) / columns
		rowHeight := max(core.Points(52), min(72, win.Height*.073))
		coverHeight := max(core.Points(164), min(464, min((win.Width-2*pad-gap)*.31, win.Height-2*pad-4*gap-163-core.Points(rows)*(rowHeight+12))))
		launch := func(out destination) func() {
			return func() { p.atlas.Set(false); j.outing.Set(out) }
		}
		muted := func() core.Color { return core.RGB(0xa7bacd) }
		content := []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Gap: gap, Height: core.Pt(coverHeight)}, Children: []core.Node{
				destinationCover(cx, "travel-city", locales.CityTitle, cityCover, coverHeight, launch(downtown)),
				destinationCover(cx, "travel-beach", locales.BeachTitle, beachCover, coverHeight, launch(coast)),
			}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 16, AlignItems: core.AlignCenter, Margin: core.Edges{Top: gap / 2}}, Children: []core.Node{
				theme.Textf(j.progress, 15, ui.Medium, muted),
				core.View{Style: core.Style{FlexGrow: 1, Height: core.Pt(1), Background: core.RGB(0x263545)}},
			}},
		}
		grid := make([]core.Node, 0, rows)
		for line := range slices.Chunk(campus, columns) {
			var buttons []core.Node
			for _, d := range line {
				buttons = append(buttons, j.atlasPlace(cx, d, rowHeight))
			}
			grid = append(grid, core.View{Style: core.Style{Direction: core.Row, Gap: 12, Height: core.Pt(rowHeight)}, Children: buttons})
		}
		content = append(content, core.View{Style: core.Style{Gap: 12}, Children: grid})
		stars := len(p.stars.Get())
		quest := locales.SkyFind(cx)
		if stars == 7 {
			quest = locales.SkyHatched(cx)
		}
		content = append(content, core.View{Style: core.Style{Direction: core.Row, Gap: 16, AlignItems: core.AlignCenter, Margin: core.Edges{Top: gap / 2}, Padding: core.Symmetric(16, 18), CornerRadius: 14, Background: core.RGB(0x101c29)}, Children: []core.Node{
			theme.Icon(lucide.Sparkles, 25, amber),
			core.View{Style: core.Style{Gap: 5, FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				theme.Textf(func() string { return locales.SkyQuest(cx) }, 15, ui.Semibold, ivory),
				core.Text{Content: quest, Style: core.Style{FontSize: 13, Color: muted()}},
			}},
			theme.Textf(func() string { return fmt.Sprintf("%d / 7", stars) }, 16, ui.Semibold, amber),
		}})
		return core.View{TestID: "sky-atlas", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), AlignItems: core.AlignCenter, Padding: core.Edges{Left: pad, Right: pad, Top: pad * .75}, Gap: gap, Gradients: []core.Gradient{core.LinearGradient(180, core.RGB(0x111e2e), core.RGB(0x080f18))}}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Width: core.Pct(100), MaxWidth: core.Pt(1360), AlignItems: core.AlignCenter, Gap: 13}, Children: []core.Node{
				theme.Icon(lucide.Compass, 29, amber), theme.Textf(func() string { return locales.CampusMap(cx) }, 28, ui.Semibold, ivory),
				core.View{Style: core.Style{FlexGrow: 1}},
				motion.Button{TestID: "atlas-close", LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: func(core.PressEvent) { p.atlas.Set(false) }, Style: core.Style{Width: core.Pt(40), Height: core.Pt(40), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 20, Background: core.RGBA(0xffffff, .08), Hover: &core.Style{Background: core.RGBA(0xffffff, .17)}}, Children: []core.Node{theme.Icon(lucide.X, 21, ivory)}},
			}},
			core.Scroll{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(1360), FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Gap: gap, Padding: core.Edges{Bottom: pad}}, Children: content},
			}},
		}}
	})
}
