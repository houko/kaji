package city

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

var rgb = core.RGB
var names = [count]func(*core.Scope) string{locales.CityGarden, locales.CityCafe, locales.CityArcade, locales.CityMarket, locales.CityMusic, locales.CitySky}

type camera struct{ scale, x, y float32 }

func follow(w, h float32, p point) camera {
	scale := min(h/805, max(w/1080, h/890))
	// Keep the whole district in view on desktop. On a phone, follow the walker.
	limit := max(0, 520-w/scale/2)
	shift := max(-limit, min(p.x, limit))
	return camera{scale, w*.5 - shift*scale, h*.5 - 403*scale}
}

func (c camera) tap(w *walk, x, y float32) {
	if c.scale <= 0 {
		return
	}
	p := point{max(-448, min((x-c.x)/c.scale, 448)), (y - c.y) / c.scale}
	v := p.closest()
	door := v.door()
	if p.x >= door.x-122 && p.x <= door.x+136 && p.y >= door.y-211 && p.y <= door.y-15 {
		w.goTo(door, v)
		return
	}
	p.y = door.y
	w.goTo(p, street)
}

type art struct {
	*core.Drawing
	night bool
}

func (a art) color(day, night uint32) core.Color {
	if a.night {
		return rgb(night)
	}
	return rgb(day)
}
func (a art) rect(c core.Color, x, y, w, h, r float32) {
	a.SetFillColor(c).BeginPath().RoundRect(x, y, w, h, r).Fill()
}
func (a art) oval(c core.Color, x, y, w, h float32) {
	a.SetFillColor(c).BeginPath().Ellipse(x, y, w, h).Fill()
}
func (a art) path(c core.Color, p ...float32) {
	a.SetFillColor(c).BeginPath().MoveTo(p[0], p[1])
	for i := 2; i < len(p); i += 2 {
		a.LineTo(p[i], p[i+1])
	}
	a.ClosePath().Fill()
}
func (a art) line(c core.Color, w, x, y, x2, y2 float32) {
	a.SetStrokeColor(c).SetLineWidth(w).BeginPath().MoveTo(x, y).LineTo(x2, y2).Stroke()
}
func (a art) text(c core.Color, s string, x, y, size float32) {
	f := core.Font{Size: core.Points(size), Weight: core.FontWeightBold}
	a.SetFillColor(c).FillText(s, x-a.TextMetrics(s, f).Width*.5, y, f)
}
func (a art) gradient(x, y, w, h float32, c1, c2 core.Color) {
	a.SetFillGradient(core.CanvasLinear(0, y, 0, y+h, core.GradientStop{Color: c1}, core.GradientStop{Offset: 1, Color: c2})).FillRect(x, y, w, h)
}
func sin(t float32) float32           { return float32(math.Sin(float64(t))) }
func cycle(t, length float32) float32 { return float32(math.Mod(float64(t), float64(length))) }

func (a art) skyline(edge, t float32) {
	a.gradient(-edge, -110, edge*2, 328, a.color(0x53bce0, 0x141743), a.color(0xffe0a2, 0xb66bb0))
	{
		x := float32(110)
		a.oval(core.RGBA(0xffefb9, .21), x, 95, 55, 55)
		a.oval(a.color(0xfff4c7, 0xffefd8), x, 95, 35, 35)
		if a.night {
			a.oval(rgb(0x343463), x+14, 85, 30, 30)
		}
	}
	for k := 0; k < 65; k++ {
		x := cycle(float32(k*139)+t*3, 2*edge) - edge
		y := float32(13 + k*47%111)
		if a.night {
			a.oval(core.RGBA(0xfffadd, .72), x, y, 1, 1)
		} else if k%6 == 0 {
			for j := 0; j < 3; j++ {
				a.oval(core.RGBA(0xfff6e6, .52), x+float32(j)*22, y, 28, float32(6+j%2*6))
			}
		}
	}
	for layer := 0; layer < 2; layer++ {
		for i := -int(edge/46) - 1; i <= int(edge/46)+1; i++ {
			x := float32(i*46 + layer*23)
			y := float32(78 + (i+1800)*(31+layer*8)%77 + layer*36)
			c := a.color(0x8fb9c3, 0x634c8c)
			if layer == 1 {
				c = a.color(0x638ca8, 0x343967)
			}
			a.rect(c, x, y, 44, 216-y, 2)
			a.rect(c, x+9, y-7, 19, 8, 1)
			a.rect(core.RGBA(0x182e58, .16), x+32, y+1, 12, 216-y, 0)
			for k := 0; k < 4; k++ {
				wy := y + 9 + float32(k*12)
				if wy > 193 {
					break
				}
				light := core.RGBA(0xfff7c9, .34)
				if a.night && (i+k)%3 == 0 {
					light = rgb(0xffc78d)
				}
				a.rect(light, x+5, wy, 21, 3, 0)
			}
		}
	}
	for _, x := range []float32{-173, 445} {
		c := a.color(0xaa5660, 0xf69c96)
		a.path(c, x-21, 206, x-6, 94, x, 33, x+6, 94, x+21, 206, x, 140)
		for j := 0; j < 3; j++ {
			a.rect(rgb(0xffe5ac), x-13, 96+float32(j*25), 26, 5, 1)
		}
		a.oval(rgb(0xff715b), x, 33, 3, 3)
	}
	a.rect(a.color(0x445777, 0x222549), -edge, 202, 2*edge, 16, 0)
	a.rect(rgb(0xffbb69), -edge, 204, 2*edge, 3, 0)
	for k := 0; k < 4; k++ {
		x := cycle(t*92+edge+80, 2*edge+470) - edge - float32(k)*112
		a.rect(rgb(0xffda93), x, 174, 110, 27, 6)
		a.rect(rgb(0xe85d48), x, 193, 110, 6, 1)
		for i := 0; i < 6; i++ {
			a.rect(a.color(0x32526a, 0xffb950), x+6+float32(i*17), 178, 14, 11, 2)
		}
	}
}

func (a art) draw(cx *core.Scope, c camera, width, t float32, p point, moving bool, book passport) {
	a.Save().Translate(c.x, c.y).Scale(c.scale, c.scale)
	defer a.Restore()
	edge := width/c.scale/2 + 540
	a.skyline(edge, t)
	a.rect(a.color(0x5fae94, 0x225164), -edge, 218, edge*2, 487, 0)
	for _, y := range []float32{north, south} {
		a.rect(a.color(0xffe4ba, 0x695880), -edge, y-89, edge*2, 124, 0)
		a.rect(a.color(0xc79072, 0x343565), -edge, y+35, edge*2, 7, 0)
		for x := -edge; x < edge; x += 56 {
			a.line(core.RGBA(0x52385b, .13), 1, x, y+35, x+32, y-20)
		}
	}
	a.rect(a.color(0x596079, 0x282949), -edge, 386, 2*edge, 79, 0)
	for x := -edge; x < edge; x += 58 {
		a.rect(rgb(0xffce7e), x, 424, 33, 3, 0)
	}
	for x := float32(-480); x <= 480; x += pitch {
		a.rect(a.color(0xffe4ba, 0x695880), x-38, 465, 76, 86, 0)
		for j := 0; j < 8; j++ {
			a.rect(core.RGBA(0xfff6e1, .8), x-30, 390+float32(j)*9, 60, 5, 1)
		}
		a.lamp(x-39, 367)
		a.lamp(x+38, 481)
	}
	for j := 0; j < 5; j++ {
		x := cycle(float32(j)*431+t*111, 2160) - 1080
		y := float32(411)
		if j%2 == 0 {
			x, y = -x, 450
		}
		if p.y > 365 && p.y < 483 && x > p.x-55 && x < p.x+55 {
			continue
		}
		a.car(x, y, j%2 == 0)
	}
	for k := 0; k < 2; k++ {
		y := float32(north + k*(south-north))
		for i := -2; i <= 2; i++ {
			x := float32(i) * pitch
			if i >= -1 && i <= 1 {
				v := venue(k*3 + i + 1)
				a.Save().Translate(x, y)
				a.venue(v, t, book.Wins[v] > 0)
				a.Restore()
			} else {
				for j := 0; j < 6; j++ {
					a.tree(x+float32(j*42)-110, y-38-float32(j%2)*36, 1.4)
				}
			}
			a.tree(x-120, y-12, 1)
			a.tree(x+117, y-41, .8)
		}
		for j := 0; j < 3; j++ {
			x := cycle(t*24+float32(j*348+113*k), 1110) - 555
			if j%2 == 0 {
				x = -x
			}
			a.person(x, y+18, 0.74, t, true, false)
		}
		if k == 0 && p.y < 482 || k == 1 && p.y >= 482 {
			a.person(p.x, p.y, 1, t, moving, true)
		}
	}
	a.gradient(-edge, 678, 2*edge, 360, a.color(0x28a8b2, 0x1c5476), a.color(0x7ee5cc, 0x111b46))
	for j := 0; j < 170; j++ {
		x := cycle(float32(j*179)+t*8, edge*2) - edge
		a.rect(core.RGBA(0xffecaa, .34), x, 685+float32(j*61%164), float32(10+j%42), 3, 1)
	}
	for x := -edge; x < edge; x += 64 {
		a.rect(a.color(0x574a60, 0x1a2338), x, 658, 6, 28, 2)
		a.rect(rgb(0xffd880), x, 657, 6, 5, 2)
	}
	a.rect(a.color(0x675369, 0x302943), -edge, 662, edge*2, 4, 0)
	// Signs stay legible above the rooftops at different window sizes.
	for v := range count {
		door := v.door()
		x, y := door.x, door.y-191
		a.rect(core.RGBA(0x11213c, .91), x-82, y-16, 164, 32, 16)
		a.path(rgb(0x17283e), x-6, y+15, x+6, y+15, x, y+21)
		a.text(rgb(0xfff5d9), names[v](cx), x, y+5, 15)
	}
}
