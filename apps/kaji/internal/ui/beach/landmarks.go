package beach

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

func (s shore) pier() {
	if s.project(-9, 0, -14).X < 0 && s.project(-9, 0, 0).X < 0 {
		return
	}
	p := s.project
	dark, wood := s.color(0x784737, 0x52354b), s.color(0xca8052, 0x9b5260)
	for i := 23; i >= 0; i-- {
		z := float32(i) * -.55
		x := -10 + .24*z
		s.poly4(dark, p(x-1, .13, z), p(x+1, .13, z), p(x+1, .03, z), p(x-1, .03, z))
		top := s.color(0xf5ba78, 0xff986e)
		if i%3 == 0 {
			top = s.color(0xe4a069, 0xe58062)
		}
		s.poly4(top, p(x-1.02, .13, z), p(x+1.02, .13, z), p(x+.89, .13, z-.52), p(x-1.15, .13, z-.52))
		if i%4 == 0 {
			for _, side := range [2]float32{-1, 1} {
				cx := x + side*.96
				upper := p(cx, .96, z)
				width := s.h * .078 / (s.pos.Z - z)
				if i > 0 {
					prev := p(cx+.528, .76, z+2.2)
					s.SetLineWidth(width*.43).SetStrokeColor(dark).BeginPath().MoveTo(prev.X, prev.Y).QuadTo((prev.X+upper.X)/2, prev.Y+width*8, upper.X, upper.Y+width*2.4).Stroke()
				}
				s.line(dark, 2*width, p(cx, -.02, z), upper)
				s.line(wood, width, p(cx-.038, .12, z), p(cx-.038, .96, z))
				s.oval(top, upper.X, upper.Y, width, width*.36)
				for k := range 3 {
					y := float32(.73) + float32(k)*.04
					s.line(core.RGB(0xffde99), width*.36, p(cx-.092, y, z), p(cx+.092, y, z))
				}
			}
		}
	}
}

// Hut faces and posts are projected independently so the visible side changes as the camera walks past.
func (s shore) huts() {
	if s.project(7, 0, -2).X > s.w && s.project(7, 0, 0).X > s.w {
		return
	}
	// Far walls must be painted before the nearer porch when looking down the row.
	first, last := 0, 2
	for first <= last {
		i := first
		if s.pos.X < float32(8+first+last) {
			i = last
			last--
		} else {
			first++
		}
		x := float32(8 + 2*i)
		wall := [3]core.Color{s.color(0x1a999b, 0x5c627f), s.color(0xfa7057, 0xd75651), s.color(0xf4b53c, 0xd67e42)}[i]
		shade := [3]core.Color{s.color(0x126971, 0x453d66), s.color(0xc8443f, 0x923852), s.color(0xdb7f2f, 0x984641)}[i]
		trim := s.color(0xfff7d9, 0xffd49b)
		p := func(a, y, z float32) xy { return s.project(x+a, y, z-.15) }
		s.poly4(core.RGBA(0x73444c, .25), p(-.8, 0, 0), p(.83, 0, 0), p(1.75, 0, 1.1), p(-.16, 0, 1.1))
		for _, side := range [2]float32{-.73, .73} {
			s.line(shade, s.h*.019, p(side, 0, 0), p(side, .36, 0))
		}
		side := float32(.81)
		if x > s.pos.X {
			side = -side
		}
		s.poly4(shade, p(side, .25, 0), p(side, 1.92, 0), p(side, 1.92, -1.6), p(side, .25, -1.6))
		roof := side * 1.2
		s.poly4(s.color(0x355069, 0x352c48), p(0, 2.65, 0), p(roof, 1.84, 0), p(roof, 1.84, -1.73), p(0, 2.65, -1.73))
		s.poly5(wall, p(-.81, .25, 0), p(.81, .25, 0), p(.81, 1.92, 0), p(0, 2.6, 0), p(-.81, 1.92, 0))
		s.poly4(trim, p(-.84, .2, 0), p(.84, .2, 0), p(.84, .3, 0), p(-.84, .3, 0))
		for j := range 9 {
			a := float32(j)*.19 - .76
			s.line(core.RGBA(0x512745, .18), 1.8, p(a, .3, 0), p(a, 1.91, 0))
		}
		s.poly4(trim, p(-.49, .3, 0), p(.49, .3, 0), p(.49, 1.83, 0), p(-.49, 1.83, 0))
		s.poly4(shade, p(-.4, .3, 0), p(.4, .3, 0), p(.4, 1.74, 0), p(-.4, 1.74, 0))
		for j := range 5 {
			y := 1.2 + float32(j)*.091
			s.line(wall, s.h*.006, p(-.31, y, 0), p(.31, y, 0))
		}
		b := p(.3, .91, 0)
		s.oval(trim, b.X, b.Y, s.h*.007, s.h*.007)
		for _, a := range [2]float32{-.97, .97} {
			s.poly4(trim, p(0, 2.69, 0), p(a, 1.88, 0), p(a, 1.75, 0), p(0, 2.55, 0))
		}
		b = p(0, 2.12, 0)
		r := s.h * .119 / s.pos.Z
		s.oval(trim, b.X, b.Y, r, r)
		s.oval(shade, b.X, b.Y, r*.68, r*.68)
	}
}

func (s shore) parasol(x, z float32) {
	if s.project(x+1.5, 0, z-1.4).X < 0 || s.project(x-1.5, 0, z-1.4).X > s.w {
		return
	}
	p := func(a, y, b float32) xy { return s.project(x+a, y, z+b) }
	r := s.h / (s.pos.Z - z)
	shadow := p(.72, 0, .48)
	s.oval(core.RGBA(0x7d4954, .22), shadow.X, shadow.Y, 1.27*r, .43*r)
	pole := s.color(0x974634, 0x653347)
	ivory := s.color(0xfff9d7, 0xffdaaa)
	s.poly4(core.RGBA(0x6a4843, .22), p(-.89, 0, .25), p(-.1, 0, .25), p(.4, 0, 1.1), p(-.52, 0, 1.1))
	s.line(pole, r*.044, p(0, 0, 0), p(0, 2.46, 0))
	s.line(ivory, r*.012, p(-.01, 0, 0), p(-.01, 2.46, 0))
	// Stripes run down the sloping canvas and across the seat of the deck chair.
	for _, side := range [2]float32{-.38, .38} {
		x1 := -.55 + side
		s.line(pole, r*.045, p(x1, .015, .25), p(x1, .68, 1.08))
		s.line(pole, r*.046, p(x1, .015, 1.05), p(x1, 1.04, .08))
	}
	for i := range 9 {
		a := -.89 + float32(i)*.076
		c := ivory
		if i%2 == 0 {
			c = s.color(0x16978d, 0x4b5169)
		}
		s.poly4(c, p(a, 1.02, .09), p(a+.079, 1.02, .09), p(a+.079, .34, .68), p(a, .34, .68))
		s.poly4(c, p(a, .34, .68), p(a+.079, .34, .68), p(a+.079, .46, 1.08), p(a, .46, 1.08))
	}
	tip := p(0, 2.38, 0)
	for i := -8; i < 8; i++ {
		a := float32(i) * math.Pi / 8
		b := a + math.Pi/8
		color := ivory
		edge := s.color(0xe9c299, 0xd99870)
		if i%2 == 0 {
			color = s.color(0xf3553e, 0xdf4352)
			edge = s.color(0xbc3833, 0x9a3246)
		}
		left, right := p(1.28*cos(a), 1.78, 1.28*sin(a)), p(1.28*cos(b), 1.78, 1.28*sin(b))
		s.SetFillColor(edge).BeginPath().MoveTo(left.X, left.Y).LineTo(right.X, right.Y).QuadTo((left.X+right.X)*.5, (left.Y+right.Y)*.5+.27*r, left.X, left.Y).Fill()
		s.poly3(color, tip, left, right)
	}
	knob := p(0, 2.4, 0)
	s.oval(ivory, knob.X, knob.Y, r*.047, r*.047)
}

func (s shore) palm(x, z, height, lean float32) {
	foot := s.project(x, 0, z)
	scale := s.h / (s.pos.Z - z)
	if foot.X < -4*scale || foot.X > s.w+4*scale {
		return
	}
	s.oval(core.RGBA(0x744545, .22), foot.X, foot.Y, scale*.57, scale*.13)
	trunk := func(u, side float32) xy {
		return s.project(x+lean*u*u+side*(.18-.099*u), u*height, z-.46*u)
	}
	for i := range 18 {
		u := float32(i) / 18
		v := u + .06
		s.poly4(s.color(0x8b5137, 0x502f42), trunk(u, -1), trunk(v, -1.05), trunk(v, 1.05), trunk(u, 1))
		s.poly4(s.color(0xc78048, 0x965047), trunk(u, -.05), trunk(v, .19), trunk(v, 1), trunk(u, 1))
		s.poly3(s.color(0x643c33, 0x3a2c40), trunk(u, -1), trunk(u+.014, -1), trunk(u+.006, 1.09))
	}
	// Split leaflets follow a bowed rib. The lighter half of each frond faces the sun.
	baseX, baseZ := x+lean, z-.46
	origin := s.project(baseX, height, baseZ)
	for i := range 12 {
		a := float32(i)*math.Pi/6 + .16
		sinA, cosA := sin(a), cos(a)
		length := height * (.52 + .11*sin(7*a))
		bend := .17 * sin(s.t*1.36+a)
		droop := .45 + .32*cos(5*a) + bend
		lenCosA, lenSinA := length*cosA, length*sinA
		leafAt := func(u, sinPi, sin268, side float32) xy {
			width := length * .165 * side * sinPi
			rise := length * (.44*sin268 - droop*u)
			return s.project(baseX+u*lenCosA-width*sinA, height+rise-.46*width, baseZ+u*lenSinA+width*cosA)
		}
		for _, side := range [2]float32{-1, 1} {
			c := s.color(0x096659, 0x283755)
			if i%3 == 1 {
				c = s.color(0x24805f, 0x38435b)
			}
			if side > 0 {
				c = s.color(0x48a455, 0x4b565e)
				if i%2 == 0 {
					c = s.color(0x82bd53, 0x78655b)
				}
			}
			s.SetFillColor(c).BeginPath().MoveTo(origin.X, origin.Y)
			for j := 1; j <= 12; j++ {
				u := float32(j) / 12
				p := leafAt(u, palmLeafSinPi[j], palmLeafSin268[j], side)
				q := leafAt(u-.046, palmNotchSinPi[j], palmNotchSin268[j], side*.42)
				s.LineTo(p.X, p.Y).LineTo(q.X, q.Y)
			}
			for j := 12; j >= 0; j-- {
				p := leafAt(float32(j)/12, palmLeafSinPi[j], palmLeafSin268[j], -.025*side)
				s.LineTo(p.X, p.Y)
			}
			s.ClosePath().Fill()
		}
	}
	for i := range 3 {
		p := trunk(.964+.028*sin(float32(i)*4), float32(i-1)*1.2)
		s.oval(s.color(0x674027, 0x3a2337), p.X, p.Y, .089*scale, .115*scale)
	}
}
