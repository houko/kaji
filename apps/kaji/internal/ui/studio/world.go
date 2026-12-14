// Package studio draws the playable company floor. The daemon owns all work
// and approvals. Leaving a scene stops only the local simulation.
package studio

import (
	_ "embed"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed office.scene.yaml
var sceneFile []byte

const Width, Height = 384, 192

type Floor struct {
	Room             string
	Names            [4]string
	Selected, Active int
	Accepted         [3]bool
}
type point struct{ x, y float32 }
type world struct {
	objects        map[string]point
	player, target point
	tick           int
	walking, left  bool
}

func load() *world {
	doc, err := sceneformat.Parse(sceneFile)
	if err != nil {
		panic(err)
	}
	w := &world{objects: make(map[string]point)}
	for _, l := range doc.Layers {
		for _, o := range l.Objects {
			w.objects[o.ID] = point{o.X, o.Y}
		}
	}
	w.player = w.objects["player"]
	w.target = w.player
	return w
}

var seats = [4]string{"lead", "seat1", "seat2", "seat3"}

func (w *world) step() {
	w.tick++
	dx, dy := w.target.x-w.player.x, w.target.y-w.player.y
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	w.walking = dist > 3
	if !w.walking {
		w.player = w.target
		return
	}
	w.left = dx < 0
	w.player.x += 3 * dx / dist
	w.player.y += 3 * dy / dist
}
func (w *world) tap(p point, f Floor, selectNPC func(int), lift func()) {
	if p.x < 54 && p.y < 109 {
		w.player = w.objects["player"]
		w.target = w.player
		lift()
		return
	}
	for i, id := range seats {
		s := w.objects[id]
		if f.Names[i] != "" && p.x > s.x-33 && p.x < s.x+33 && p.y > s.y-68 && p.y < s.y+12 {
			w.target = point{s.x, 163}
			selectNPC(i)
			return
		}
	}
	w.target = point{max(16, min(368, p.x)), max(146, min(177, p.y))}
}

func View(cx *core.Scope, floor func() Floor, selectNPC func(int), lift func()) core.Node {
	w := load()
	frame := core.NewSignal(cx, 0)
	loop := &gameloop.Loop{Rate: 24, PauseOnLeave: gameloop.LeaveBackground, Update: func(time.Duration) {
		w.step()
		if w.walking || w.tick%4 == 0 {
			frame.Set(w.tick)
		}
	}}
	loop.Run(cx)
	var scale, offset float32
	return core.Canvas{TestID: "studio-floor", Label: "Kaji HQ", Style: core.Style{Width: core.Pct(100), AspectRatio: 2},
		OnPress: func(e core.PressEvent) {
			if scale > 0 {
				w.tap(point{(float32(e.Position.X) - offset) / scale, float32(e.Position.Y) / scale}, floor(), selectNPC, lift)
			}
		},
		Draw: func(d *core.Drawing, size core.Size) {
			_ = frame.Get()
			scale = min(float32(size.Width)/Width, float32(size.Height)/Height)
			offset = (float32(size.Width) - Width*scale) / 2
			d.Save().Translate(offset, 0).Scale(scale, scale)
			w.paint(brush{d}, floor())
			d.Restore()
		}}
}

type brush struct{ *core.Drawing }

func (d brush) box(x, y, w, h float32, c uint32) { d.SetFillColor(core.RGB(c)).FillRect(x, y, w, h) }
func (d brush) label(x, y float32, text string, c uint32) {
	font := core.Font{Size: 8, Weight: core.FontWeightSemibold}
	for len([]rune(text)) > 1 && d.TextMetrics(text, font).Width > 60 {
		r := []rune(strings.TrimSuffix(text, "…"))
		if len(r) < 2 {
			break
		}
		text = string(r[:len(r)-1]) + "…"
	}
	d.SetFillColor(core.RGB(c)).FillText(text, x-float32(d.TextMetrics(text, font).Width)/2, y, font)
}
func (w *world) paint(d brush, f Floor) {
	accent := map[string]uint32{"product": 0xffb765, "engineering": 0x54e6d1, "launch": 0xf78eb6}[f.Room]
	ink := uint32(0x152039)
	d.box(0, 0, 384, 192, ink)
	for x := float32(0); x < 384; x += 24 {
		d.box(x+1, 0, 23, 94, 0x364763)
		d.box(x+2, 0, 1, 94, 0x425575)
	}
	d.box(0, 94, 384, 98, 0x23324c)
	for j := 0; j < 6; j++ {
		for i := 0; i < 13; i++ {
			x, y := float32(i*32), float32(96+j*16)
			d.box(x, y, 31, 15, []uint32{0x425974, 0x3c516e}[(i+j)%2])
			d.box(x, y, 31, 1, 0x506986)
		}
	}
	d.box(0, 91, 384, 2, accent)
	// Sunset through the long office window, with slowly blinking city lights.
	p := w.objects["window"]
	d.Save().Translate(p.x, p.y)
	d.box(-4, -4, 156, 84, ink)
	for i, c := range []uint32{0x393b82, 0x50519d, 0x7662b1, 0xad78b9, 0xe490a1, 0xffb77d, 0xffd791} {
		d.box(0, float32(i)*10, 148, 12, c)
	}
	for i := 0; i < 13; i++ {
		d.box(float32(5+i*43%140), float32(4+i*13%25), 1, 1, 0xfff6dd)
	}
	d.box(92, 15, 14, 18, 0xffecb2)
	d.box(90, 18, 18, 12, 0xffecb2)
	for i := 0; i < 15; i++ {
		x, y := float32(i*10), float32(33+(i*19)%24)
		d.box(x, y, 9, 76-y, 0x343b69)
		for j := 0; j < 3; j++ {
			if (i+j+w.tick/36)%4 != 0 {
				d.box(x+2, y+4+float32(j*5), 3, 2, 0xffce84)
			}
		}
	}
	for _, x := range []float32{0, 47, 98, 146} {
		d.box(x, 0, 3, 76, ink)
	}
	d.box(-4, 74, 156, 4, 0x7684aa)
	d.Restore()
	p = w.objects["lift"]
	d.Save().Translate(p.x, p.y)
	d.box(-3, -4, 42, 66, ink)
	d.box(0, 0, 36, 60, 0x7684aa)
	d.box(3, 3, 30, 57, 0x495a7c)
	d.box(17, 3, 2, 57, ink)
	d.box(5, -16, 26, 10, ink)
	d.label(18, -8, "LIFT", accent)
	for i := 0; i < 4; i++ {
		d.box(15+float32(i), 22-float32(i), 2, 2, accent)
		d.box(18+float32(i), 19+float32(i), 2, 2, accent)
	}
	d.Restore()
	w.props(d, f.Room, accent)
	p = w.objects["coffee"]
	d.box(p.x-10, p.y-25, 22, 26, ink)
	d.box(p.x-8, p.y-23, 18, 12, 0x8395b0)
	d.box(p.x-4, p.y-9, 7, 6, 0xffe6bb)
	d.box(p.x+5, p.y-21, 3, 3, accent)
	p = w.objects["tree"]
	d.box(p.x-5, p.y-10, 11, 11, 0xf09361)
	for i := 0; i < 5; i++ {
		d.box(p.x-10+float32(i*4), p.y-16-float32(i*11%9), 5, 8+float32(i*11%9), []uint32{0x4dae94, 0x81e8b9}[i%2])
	}
	for i, id := range seats {
		s := w.objects[id]
		d.box(s.x-30, s.y-14, 60, 19, ink)
		d.box(s.x-29, s.y-13, 58, 12, 0xad6661)
		d.box(s.x-29, s.y-13, 58, 3, 0xffc288)
		d.box(s.x-26, s.y-1, 3, 7, ink)
		d.box(s.x+23, s.y-1, 3, 7, ink)
		if f.Names[i] == "" {
			d.box(s.x-11, s.y-27, 22, 12, 0x263852)
			d.box(s.x-9, s.y-25, 18, 9, 0x516381)
			d.label(s.x, s.y-18, "+", 0xc5d2ed)
			continue
		}
		color := []uint32{accent, 0x8ec8ff, 0xff91ab, 0xb09aff}[i]
		d.box(s.x-33, s.y-64, 66, 14, ink)
		if i == f.Selected {
			d.box(s.x-33, s.y-51, 66, 2, color)
		}
		d.label(s.x, s.y-54, f.Names[i], 0xffffff)
		w.actor(d, point{s.x - 9, s.y - 12}, color, i, false)
		d.box(s.x+4, s.y-29, 20, 15, ink)
		d.box(s.x+6, s.y-27, 16, 11, 0x375578)
		for k := 0; k < 3; k++ {
			d.box(s.x+8, s.y-25+float32(3*k), float32(4+(k*3+w.tick/9)%8), 1, color)
		}
		if f.Active == i {
			d.box(s.x-27, s.y-7, float32(w.tick%55), 2, color)
		}
	}
	if w.walking {
		d.box(w.target.x-5, w.target.y, 10, 2, accent)
	}
	w.actor(d, w.player, 0xffd36d, 4, true)
	d.label(w.player.x, w.player.y+10, "CEO", 0xffe4a3)
	for i, done := range f.Accepted {
		x := float32(325 + i*17)
		color := uint32(0x515e80)
		if done {
			color = 0xffcf72
		}
		d.box(x, 177, 10, 5, color)
		d.box(x+3, 174, 4, 11, color)
	}
}

func (w *world) actor(d brush, p point, c uint32, i int, ceo bool) {
	d.Save().Translate(float32(math.Round(float64(p.x))), float32(math.Round(float64(p.y))))
	defer d.Restore()
	if ceo && w.left {
		d.Scale(-1, 1)
	}
	ink := uint32(0x131d37)
	d.box(-11, -1, 22, 3, 0x26344f)
	step := float32(0)
	if ceo && w.walking {
		step = float32((w.tick/3)%2*4 - 2)
	}
	d.box(-7+step, -6, 6, 6, ink)
	d.box(2-step, -6, 6, 6, ink)
	if (w.tick/10+i)%2 == 0 {
		d.Translate(0, -1)
	}
	d.box(-9, -16, 18, 12, ink)
	d.box(-7, -15, 14, 9, c)
	d.box(-11, -12, 3, 6, c)
	d.box(8, -12, 3, 6, c)
	d.box(-2, -14, 4, 6, 0xffffff)
	d.box(-11, -30, 22, 16, ink)
	d.box(-13, -27, 26, 10, ink)
	d.box(-10, -29, 20, 14, c)
	d.box(-8, -26, 17, 9, ink)
	d.box(-7, -28, 11, 1, 0xffffff)
	h := float32(4)
	if (w.tick+i*9)%59 < 3 {
		h = 1
	}
	d.box(-4, -24, 3, h, 0xb7fff3)
	d.box(4, -24, 3, h, 0xb7fff3)
	if ceo {
		for j := 0; j < 3; j++ {
			d.box(float32(-7+j*6), -35, 3, 5, c)
		}
		d.box(-7, -32, 15, 3, c)
	} else {
		d.box(-1, -34, 2, 5, ink)
		d.box(-2, -36, 4, 4, c)
		d.box(-13, -25, 3, 7, c)
		d.box(10, -25, 3, 7, c)
	}
}

func (w *world) props(d brush, room string, c uint32) {
	for _, name := range map[string][]string{"product": {"board", "books"}, "engineering": {"servers", "monitor"}, "launch": {"rocket", "chart"}}[room] {
		p := w.objects[name]
		d.Save().Translate(p.x, p.y)
		switch name {
		case "board":
			d.box(-2, -2, 55, 41, 0x192840)
			d.box(0, 0, 51, 37, 0xe3e7cf)
			for i := 0; i < 6; i++ {
				x, y := float32(4+i%3*16), float32(4+i/3*15)
				d.box(x, y, 10, 10, []uint32{c, 0x8bd9af, 0xf3929f}[i%3])
				d.box(x+2, y+2, 6, 1, 0x966963)
			}
		case "books":
			for i := 0; i < 9; i++ {
				h := float32(12 + i*17%12)
				d.box(float32(i*6), -h, 5, h, []uint32{c, 0x78dac1, 0x89a8fb}[i%3])
			}
			d.box(-3, 0, 61, 4, 0xfbb271)
		case "servers":
			for i := 0; i < 4; i++ {
				y := float32(i * 10)
				d.box(0, y, 45, 9, 0x14233a)
				d.box(3, y+3, 23, 2, 0x43556d)
				if (w.tick/8+i)%3 != 0 {
					d.box(36, y+3, 4, 3, c)
				}
			}
		case "monitor", "chart":
			d.box(0, 0, 70, 35, 0x16243d)
			d.box(2, 2, 66, 2, c)
			if name == "chart" {
				for i := 0; i < 7; i++ {
					h := float32(6 + i*3)
					d.box(5+float32(i*9), 31-h, 6, h, c)
				}
			} else {
				for i := 0; i < 6; i++ {
					d.box(6+float32(i%3*4), 8+float32(i*4), float32(12+(w.tick/7+i*9)%34), 2, []uint32{c, 0x8f9de8, 0xffb56e}[i%3])
				}
			}
		case "rocket":
			d.box(-5, 33, 10, float32(9+w.tick%4), 0xffb14c)
			d.box(-13, 22, 26, 13, c)
			d.box(-8, 7, 16, 25, 0xf8eee2)
			d.box(-5, 3, 10, 6, c)
			d.box(-2, 0, 4, 4, c)
			d.box(-4, 13, 8, 8, 0x395787)
		}
		d.Restore()
	}
}
