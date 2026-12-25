package city

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

var hints = [count]func(*core.Scope) string{locales.CityGardenHint, locales.CityCafeHint, locales.CityArcadeHint, locales.CityMarketHint, locales.CityMusicHint, locales.CitySkyHint}
var notes = []string{"C", "D", "E", "G", "A"}

func keyCount(v venue) int { return [count]int{9, 3, 6, 3, 5, 3}[v] }

// Interaction points are the centers of the same meshes that receive the user's taps.
func keyPoint(v venue, i int) vec {
	p := vec{X: float32(i-1) * 1.03, Y: 1.62, Z: -counter}
	switch v {
	case garden, arcade:
		p.X = float32(i%3-1) * .83
		p.Y = 2.49 - float32(i/3)*.59
	case music:
		p.X = float32(i-2) * .59
	case sky:
		p.Y = 1.27
	}
	return p
}

// The scope owns the output stream. Only the audio thread advances the oscillator.
func keyboard(cx *core.Scope) func(int) bool {
	var output *audio.Output
	var key atomic.Int32
	var sample int
	var frequency float64
	return func(i int) bool {
		key.Store(int32(i + 1))
		if output != nil {
			return true
		}
		out, err := audio.NewOutput(cx, audio.OutputConfig{Channels: 1, SampleRate: 44100, Render: func(buf []float32) int {
			if k := key.Swap(0); k != 0 {
				frequency = [...]float64{261.63, 293.66, 329.63, 392, 440}[k-1]
				sample = 0
			}
			clear(buf)
			for j := range buf {
				if sample >= 22050 {
					break
				}
				t := float64(sample) / 44100
				buf[j] = float32(.18 * math.Sin(2*math.Pi*frequency*t) * math.Exp(-11*t) * min(1, t*150))
				sample++
			}
			return len(buf)
		}})
		if err != nil {
			return false
		}
		if err = out.Start(); err != nil {
			out.Close()
			return false
		}
		output = out
		return true
	}
}

func activity(cx *core.Scope, v venue, book *core.Persisted[passport], view *core.Signal[cameraView], closePanel, focus func()) core.Node {
	start := newRound(v)
	game := core.NewSignal(cx, start)
	failed := core.NewSignal(cx, false)
	muted := core.NewSignal(cx, false)
	sound := keyboard(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		g := game.Get()
		play := func(i int) func() {
			return func() {
				r := game.GetUntracked()
				if r.won || r.miss {
					return
				}
				if v == music && !muted.GetUntracked() {
					muted.Set(!sound(i))
				}
				r.play(i)
				if r.won {
					p := book.GetUntracked()
					p.Wins[v]++
					failed.Set(book.Set(p) != nil)
				}
				game.Set(r)
			}
		}
		message := hints[v](cx)
		if g.won {
			message = locales.CityWon(cx)
		}
		if failed.Get() {
			message = locales.CityUnstored(cx)
		}
		if g.miss {
			message = locales.CityMiss(cx)
		}
		title := core.View{Style: row, Children: []core.Node{
			theme.Icon(symbols[v], 23, fixed(gold)), theme.Textf(func() string { return names[v](cx) }, 21, ui.Semibold, fixed(paper)),
		}}
		items := []core.Node{title, core.Text{Content: message, Style: core.Style{FontSize: 14, Color: paper}}}
		if task := g.task(cx); task != "" {
			items = append(items, core.Text{Content: task, Style: core.Style{FontSize: 16, FontWeight: core.FontWeightSemibold, Color: gold}})
		}
		if muted.Get() {
			items = append(items, theme.Textf(func() string { return locales.CityMuted(cx) }, 12, ui.Medium, fixed(gold)))
		}
		retry := locales.CityRetry(cx)
		if g.won {
			retry = locales.CityAgain(cx)
		}
		top := core.Style{Position: core.Absolute, Top: core.Pt(cx.Env().TitleBar().Top + 12), Left: core.Pt(0), Right: core.Pt(0), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone}
		bottom := row
		bottom.Position = core.Absolute
		bottom.Left, bottom.Right, bottom.Bottom = core.Pt(0), core.Pt(0), core.Pt(22)
		bottom.PointerEvents = core.PointerEventsBoxNone
		layer := cover
		layer.PointerEvents = core.PointerEventsBoxNone
		return core.View{TestID: "city-game", Style: layer, Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				cam := view.Get()
				vp, vpOK := cam.viewProj()
				var props []core.Node
				if vpOK {
					for i := 0; i < keyCount(v); i++ {
						p := keyPoint(v, i)
						x, y, shown := cam.projectVP(vp, v.local(p.X, p.Y, p.Z))
						if !shown {
							continue
						}
						ic, label, bg, show := g.face(cx, i)
						props = append(props, core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(core.Points(x - 41)), Top: core.Pt(core.Points(y - 22)), Width: core.Pt(82), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone}, Children: []core.Node{
							button("key-"+strconv.Itoa(i), ic, label, show, bg, play(i)),
						}})
					}
				}
				if v == sky {
					props = append(props, g.orbits(cam))
				}
				return core.View{Style: layer, Children: props}
			}),
			core.View{Style: top, Children: []core.Node{core.View{Style: core.Style{Background: core.RGBA(0x132239, .9), CornerRadius: 21, MaxWidth: core.Pct(94), Padding: core.Symmetric(12, 18), AlignItems: core.AlignCenter, Gap: 5}, Children: items}}},
			core.View{Style: bottom, Children: []core.Node{
				button("close", lucide.ArrowLeft, locales.CityStreet(cx), cx.Env().Window().Width > 430, paper, closePanel),
				button("focus", symbols[v], names[v](cx), false, paper, focus),
				button("repeat", lucide.RotateCcw, retry, true, gold, func() {
					if g.won {
						start = newRound(v)
					}
					failed.Set(false)
					game.Set(start)
					focus()
				}),
			}},
		}}
	})
}
func (g round) task(cx *core.Scope) string {
	var sequence []string
	switch g.place {
	case cafe:
		for _, k := range g.pattern[:3] {
			sequence = append(sequence, []string{locales.CityCoffee(cx), locales.CityMilk(cx), locales.CityIce(cx)}[k])
		}
	case music:
		for _, k := range g.pattern {
			sequence = append(sequence, notes[k])
		}
	case market:
		return "◈  " + strconv.Itoa(max(g.coins, 0))
	}
	if g.place == cafe || g.place == music {
		for j := 0; j < g.progress; j++ {
			sequence[j] = "✓ " + sequence[j]
		}
	}
	return strings.Join(sequence, "  →  ")
}

func (g round) face(cx *core.Scope, i int) (icon, string, core.Color, bool) {
	n := strconv.Itoa(i + 1)
	switch g.place {
	case garden:
		if g.flowers[i] {
			return lucide.Flower2, n, gold, false
		}
		return lucide.Sprout, n, rgb(0x7aebbb), false
	case arcade:
		if g.first == i || g.second == i || g.matched[i] {
			bg := gold
			if g.matched[i] {
				bg = rgb(0x7aebbb)
			}
			return []icon{lucide.Heart, lucide.Gem, lucide.Rabbit}[g.pattern[i]], n, bg, false
		}
		return lucide.Gamepad2, n, rgb(0xbba0f6), false
	case cafe:
		return []icon{lucide.Coffee, lucide.Milk, lucide.Snowflake}[i], []string{locales.CityCoffee(cx), locales.CityMilk(cx), locales.CityIce(cx)}[i], paper, false
	case music:
		return nil, notes[i], paper, true
	case market:
		return []icon{lucide.Cherry, lucide.Croissant, lucide.Pizza}[i], strconv.Itoa(prices[i]), paper, true
	default:
		return lucide.Orbit, n, orbitColors[i], true
	}
}

var orbitColors = [3]core.Color{gold, rgb(0x7aebbb), rgb(0xf095cd)}

var orbitRingSinCos = func() (pts [61][2]float32) {
	for j := range pts {
		angle := float32(j) * math.Pi / 30
		pts[j] = [2]float32{sin(angle), cos(angle)}
	}
	return pts
}()

func (g round) orbits(cam cameraView) core.Node {
	style := cover
	style.PointerEvents = core.PointerEventsNone
	return core.Canvas{Style: style, Draw: func(d *core.Drawing, size core.Size) {
		vp, ok := cam.viewProj()
		if !ok {
			return
		}
		d.Ops = slices.Grow(d.Ops, 220)
		// Pre-project ring center and X/Y basis into clip space so each sample avoids a full Mat4*Vec4.
		center := sky.local(0, 2.41, -5.87)
		side := sky.side()
		c0x := vp[0]*center.X + vp[4]*center.Y + vp[8]*center.Z + vp[12]
		c0y := vp[1]*center.X + vp[5]*center.Y + vp[9]*center.Z + vp[13]
		c0z := vp[2]*center.X + vp[6]*center.Y + vp[10]*center.Z + vp[14]
		c0w := vp[3]*center.X + vp[7]*center.Y + vp[11]*center.Z + vp[15]
		bxX, bxY, bxZ, bxW := vp[0]*side, vp[1]*side, vp[2]*side, vp[3]*side
		byX, byY, byZ, byW := vp[4], vp[5], vp[6], vp[7]
		halfW, halfH := cam.width*0.5, cam.height*0.5
		for i, k := range g.angles {
			r := float32(i)*.26 + .29
			rxX, rxY, rxZ, rxW := r*bxX, r*bxY, r*bxZ, r*bxW
			ryX, ryY, ryZ, ryW := r*byX, r*byY, r*byZ, r*byW
			d.SetStrokeColor(orbitColors[i]).SetLineWidth(2).BeginPath()
			for j, sc := range orbitRingSinCos {
				s, c := sc[0], sc[1]
				cw := c0w + s*rxW + c*ryW
				if cw <= 1e-6 {
					return
				}
				invW := 1 / cw
				ndcX := (c0x + s*rxX + c*ryX) * invW
				ndcY := (c0y + s*rxY + c*ryY) * invW
				ndcZ := (c0z + s*rxZ + c*ryZ) * invW
				if ndcX < -1 || ndcX > 1 || ndcY < -1 || ndcY > 1 || ndcZ < 0 || ndcZ > 1 {
					return
				}
				x := (ndcX + 1) * halfW
				y := (1 - ndcY) * halfH
				if j == 0 {
					d.MoveTo(x, y)
				} else {
					d.LineTo(x, y)
				}
			}
			d.Stroke()
			sc := orbitRingSinCos[(k*10)%60]
			s, c := sc[0], sc[1]
			var x, y float32
			if cw := c0w + s*rxW + c*ryW; cw > 1e-6 {
				invW := 1 / cw
				x = ((c0x+s*rxX+c*ryX)*invW + 1) * halfW
				y = (1 - (c0y+s*rxY+c*ryY)*invW) * halfH
			}
			d.SetFillColor(orbitColors[i]).BeginPath().Ellipse(x, y, 8, 8).Fill()
		}
	}}
}
