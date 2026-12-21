package city

import (
	"math"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

var hints = [count]func(*core.Scope) string{locales.CityGardenHint, locales.CityCafeHint, locales.CityArcadeHint, locales.CityMarketHint, locales.CityMusicHint, locales.CitySkyHint}
var notes = []string{"C", "D", "E", "G", "A"}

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

func activity(cx *core.Scope, v venue, book *core.Persisted[passport], closePanel func()) core.Node {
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
			ui.Icon(symbols[v], 23, fixed(gold)), ui.Textf(func() string { return names[v](cx) }, 21, ui.Semibold, fixed(paper)),
		}}
		items := []core.Node{title, core.Text{Content: message, Style: core.Style{FontSize: 14, Color: paper}}}
		items = append(items, g.board(cx, play)...)
		if muted.Get() {
			items = append(items, ui.Textf(func() string { return locales.CityMuted(cx) }, 12, ui.Medium, fixed(gold)))
		}
		retry := locales.CityRetry(cx)
		if g.won {
			retry = locales.CityAgain(cx)
		}
		items = append(items, core.View{Style: row, Children: []core.Node{
			button("close", lucide.ArrowLeft, locales.CityStreet(cx), true, paper, closePanel),
			button("repeat", lucide.RotateCcw, retry, true, gold, func() {
				if g.won {
					start = newRound(v)
				}
				failed.Set(false)
				game.Set(start)
			}),
		}})
		return modal("game", items)
	})
}

func (g round) board(cx *core.Scope, play func(int) func()) []core.Node {
	var items, cells []core.Node
	add := func(i int, ic icon, label string, bg core.Color, show bool) {
		cells = append(cells, button("key-"+strconv.Itoa(i), ic, label, show, bg, play(i)))
	}
	finishRow := func() {
		items = append(items, core.View{Style: row, Children: cells})
		cells = nil
	}
	switch g.place {
	case garden, arcade:
		for i := 0; i < 9; i++ {
			label := strconv.Itoa(i + 1)
			if g.place == garden {
				if g.flowers[i] {
					add(i, lucide.Flower2, label, rgb(0x7aebbb), false)
				} else {
					add(i, lucide.Sprout, label, rgb(0x91abc5), false)
				}
			} else {
				if i == 6 {
					break
				}
				face := lucide.Gamepad2
				bg := rgb(0xbba0f6)
				if g.first == i || g.second == i || g.matched[i] {
					face = []icon{lucide.Heart, lucide.Gem, lucide.Rabbit}[g.pattern[i]]
					bg = gold
					if g.matched[i] {
						bg = rgb(0x7aebbb)
					}
				}
				add(i, face, label, bg, false)
			}
			if i%3 == 2 {
				finishRow()
			}
		}
	case cafe:
		names := []string{locales.CityCoffee(cx), locales.CityMilk(cx), locales.CityIce(cx)}
		recipe := make([]string, 3)
		for i, ic := range []icon{lucide.Coffee, lucide.Milk, lucide.Snowflake} {
			recipe[i] = names[g.pattern[i]]
			if i < g.progress {
				recipe[i] = "✓ " + recipe[i]
			}
			add(i, ic, names[i], paper, false)
		}
		items = append(items, core.Canvas{Style: core.Style{Width: core.Pt(240), Height: core.Pt(100)}, Draw: func(d *core.Drawing, size core.Size) {
			a := art{d, false}
			a.oval(rgb(0x0e1c33), 120, 89, 70, 9)
			a.oval(paper, 120, 86, 63, 7)
			a.oval(paper, 158, 50, 24, 23)
			a.oval(dark, 158, 50, 16, 15)
			a.rect(paper, 77, 10, 86, 78, 15)
			a.rect(rgb(0x9bc4d3), 83, 15, 74, 67, 11)
			for i := 0; i < g.progress; i++ {
				col := [...]uint32{0x9f5637, 0xffe9bd, 0x73e2f6}[g.pattern[i]]
				a.rect(rgb(col), 84, 61-float32(i*22), 72, 20, 6)
			}
			a.rect(paper, 73, 6, 94, 9, 4)
			a.rect(core.RGBA(0xffffff, .5), 90, 20, 6, 46, 3)
		}}, core.Text{Content: strings.Join(recipe, "  →  "), Style: core.Style{FontSize: 15, Color: gold}})
		finishRow()
	case music:
		for i, note := range notes {
			add(i, nil, note, paper, true)
		}
		items = append(items, core.Canvas{Style: core.Style{Width: core.Pt(260), Height: core.Pt(94)}, Draw: func(d *core.Drawing, size core.Size) {
			a := art{d, false}
			for i, k := range g.pattern {
				c := paper
				if i < g.progress {
					c = rgb(0x7aebbb)
				} else if i == g.progress {
					c = gold
				}
				x := float32(i*43 + 22)
				h := float32(k*12 + 21)
				a.rect(c, x-15, 71-h, 30, h, 7)
				a.text(c, notes[k], x, 90, 14)
			}
		}})
		finishRow()
	case market:
		items = append(items, core.View{Style: row, Children: []core.Node{
			ui.Icon(lucide.Coins, 30, fixed(gold)), ui.Textf(func() string { return strconv.Itoa(max(g.coins, 0)) }, 34, ui.Semibold, fixed(gold)),
		}})
		for i, ic := range []icon{lucide.Cherry, lucide.Croissant, lucide.Pizza} {
			label := []string{locales.CityFruit(cx), locales.CityBread(cx), locales.CityPizza(cx)}[i]
			if cx.Env().Window().Width < 416 {
				label = ""
			} else {
				label += " "
			}
			add(i, ic, label+strconv.Itoa(prices[i]), paper, true)
		}
		finishRow()
	case sky:
		colors := [...]core.Color{gold, rgb(0x7aebbb), rgb(0xf095cd)}
		items = append(items, core.Canvas{Style: core.Style{Width: core.Pt(186), Height: core.Pt(186)}, Draw: func(d *core.Drawing, size core.Size) {
			a := art{d, true}
			for i, k := range g.angles {
				angle := float32(k) * math.Pi / 3
				r := float32(i*25 + 31)
				d.SetStrokeColor(colors[i]).SetLineWidth(2).BeginPath().Ellipse(93, 93, r, r).Stroke()
				a.oval(colors[i], 93+r*sin(angle), 93-r*sin(angle+math.Pi/2), 9, 9)
			}
			a.oval(paper, 93, 93, 11, 11)
		}})
		for i, c := range colors {
			add(i, lucide.Orbit, strconv.Itoa(i+1), c, true)
		}
		finishRow()
	}
	return items
}
