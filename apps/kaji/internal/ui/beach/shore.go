package beach

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

type xy = math3d.Vec2
type shore struct {
	*core.Drawing
	matrix           math3d.Mat4
	pos              point
	yaw              float32
	sinYaw, cosYaw   float32
	w, h, t, horizon float32
	dusk             bool
}

var (
	sandPebbleCos   [360]float32
	palmLeafSinPi   [13]float32
	palmLeafSin268  [13]float32
	palmNotchSinPi  [13]float32
	palmNotchSin268 [13]float32
)

func init() {
	for i := range sandPebbleCos {
		sandPebbleCos[i] = cos(float32(i))
	}
	for j := 0; j <= 12; j++ {
		u := float32(j) / 12
		palmLeafSinPi[j] = sin(u * math.Pi)
		palmLeafSin268[j] = sin(2.68 * u)
		un := u - .046
		palmNotchSinPi[j] = sin(un * math.Pi)
		palmNotchSin268[j] = sin(2.68 * un)
	}
}

func sin(x float32) float32 { return float32(math.Sin(float64(x))) }
func cos(x float32) float32 { return float32(math.Cos(float64(x))) }

func (s shore) color(day, dusk uint32) core.Color {
	if s.dusk {
		return core.RGB(dusk)
	}
	return core.RGB(day)
}

func (s shore) project(x, y, z float32) xy {
	p := s.matrix.MulVec4(math3d.Vec4{X: x, Y: y, Z: z, W: 1})
	// Geometry outside the camera stays on its own side of the image plane.
	inv := 1 / max(.1, p.W)
	return xy{X: (1 + p.X*inv) * s.w * .5, Y: (1 - p.Y*inv) * s.h * .5}
}

func (s shore) oval(c core.Color, x, y, rx, ry float32) {
	s.SetFillColor(c).BeginPath().Ellipse(x, y, rx, ry).Fill()
}

func (s shore) poly3(c core.Color, a, b, d xy) {
	s.SetFillColor(c).BeginPath().MoveTo(a.X, a.Y).LineTo(b.X, b.Y).LineTo(d.X, d.Y).ClosePath().Fill()
}

func (s shore) poly4(c core.Color, a, b, d, e xy) {
	s.SetFillColor(c).BeginPath().MoveTo(a.X, a.Y).LineTo(b.X, b.Y).LineTo(d.X, d.Y).LineTo(e.X, e.Y).ClosePath().Fill()
}

func (s shore) poly5(c core.Color, a, b, d, e, f xy) {
	s.SetFillColor(c).BeginPath().MoveTo(a.X, a.Y).LineTo(b.X, b.Y).LineTo(d.X, d.Y).LineTo(e.X, e.Y).LineTo(f.X, f.Y).ClosePath().Fill()
}

func (s shore) line(c core.Color, width float32, a, b xy) {
	s.SetStrokeColor(c).SetLineWidth(width).BeginPath().MoveTo(a.X, a.Y).LineTo(b.X, b.Y).Stroke()
}

func gradient(top, bottom float32, a, b, c core.Color) *core.CanvasGradient {
	return core.CanvasLinear(0, top, 0, bottom, core.GradientStop{Color: a}, core.GradientStop{Offset: .58, Color: b}, core.GradientStop{Offset: 1, Color: c})
}

func draw(d *core.Drawing, w, h float32, visitor walk, t float32, dusk bool) {
	cam := visitor.camera(w, h)
	sy, cy := sin(visitor.yaw), cos(visitor.yaw)
	s := shore{Drawing: d, matrix: cam.ViewProj(), pos: cam.Pos, yaw: visitor.yaw, sinYaw: sy, cosYaw: cy, w: w, h: h, t: t, dusk: dusk}
	s.horizon = s.project(s.pos.X+sy*100, s.pos.Y, s.pos.Z-cy*100).Y
	sun := s.sky()
	s.sea(sun)
	s.sand()
	s.tideline()
	s.pier()
	s.huts()
	s.palm(6, .1, 3.2, .94)
	s.parasol(3.1, .95)
	s.palm(-4, 1.48, 3.86, 1.18)
	s.palm(-13.5, 1.85, 3.48, 1.16)
	s.palm(14, 1.8, 4, -1.3)
}

// All distant features follow the camera, with slower parallax than the foreground.
func (s shore) sky() float32 {
	h, w, sea := s.h, s.w, s.horizon
	s.SetFillGradient(gradient(0, sea, s.color(0x4bb3d8, 0x62568f), s.color(0x94e0ed, 0xf08479), s.color(0xfff4cf, 0xffd78d))).FillRect(0, 0, w, sea+1)
	x := w*.64 - s.pos.X*h*.006 - h*s.sinYaw
	y := sea - h*.158
	if s.dusk {
		y = sea - h*.043
	}
	radius := min(h, w*1.5) * .056
	s.SetFillGradient(core.CanvasRadial(x, y, 0, x, y, h*.28, core.GradientStop{Color: core.RGBA(0xfff9ae, .78)}, core.GradientStop{Offset: 1, Color: core.RGBA(0xffe78c, 0)})).FillRect(0, 0, w, sea)
	s.oval(core.RGB(0xfffbd9), x, y, radius, radius)
	for i := range 8 {
		u := float32(i)
		cx := w*(u*.193-.13) + h*(.03*sin(.048*s.t+u)-s.pos.X*.008-s.sinYaw)
		cy := sea - h*(.067+.132*(.5+.5*sin(u*2.88)))
		size := min(h, w*.86) * (.038 + .024*cos(u*2.7))
		s.Save().Translate(cx, cy).Scale(size, size)
		s.SetFillColor(s.color(0xfffef0, 0xffcba3)).BeginPath().MoveTo(-2, 0).QuadTo(-1.9, -.3, -1.25, -.26).CubicTo(-1.23, -.62, -.94, -.84, -.62, -.73).CubicTo(-.49, -1.65, .72, -1.38, .63, -.51).QuadTo(1, -.7, 1.18, -.24).QuadTo(1.73, -.3, 2.1, 0).ClosePath().Fill()
		s.SetFillColor(s.color(0xe1f5ea, 0xf7a88f)).BeginPath().MoveTo(-1.68, 0).QuadTo(-.5, -.12, .23, -.59).QuadTo(.06, -.29, .81, -.34).LineTo(1.56, 0).Fill()
		s.Restore()
	}
	for i := range 5 {
		f := float32(i)
		x := w*.4 + h*(.061*f-.1+.11*sin(s.t*.08)-s.pos.X*.009-s.sinYaw)
		y := h * (.16 + .027*sin(3*f) + .013*sin(.6*s.t+f))
		k := h * (.009 + .005*cos(2*f))
		flap := .42 + .26*sin(s.t*3+2*f)
		s.Save().Translate(x, y).Scale(k, k)
		s.SetFillColor(s.color(0x275464, 0x473353)).BeginPath().MoveTo(-1, -flap).QuadTo(-.34, -flap, 0, -.1).QuadTo(.38, -flap, 1, -flap).QuadTo(.27, -flap*.55, 0, .19).ClosePath().Fill()
		s.Restore()
	}
	return x
}

func (s shore) sea(sun float32) {
	h, w, y := s.h, s.w, s.horizon
	s.SetFillGradient(gradient(y, h*.72, s.color(0x1685ad, 0x64588e), s.color(0x1dc8c1, 0xc07b94), s.color(0xacedd4, 0xffc6a1))).FillRect(0, y, w, h-y)
	// Headlands on opposite sides of the mouth of the bay.
	for _, side := range [2]float32{-1, 1} {
		ox := w*(.5+side*.32) - s.pos.X*h*.012 - h*s.sinYaw
		s.Save().Translate(ox, y).Scale(-side*min(h, w*.84), min(h, w*.84))
		s.SetFillColor(s.color(0x63abb2, 0x77628c)).BeginPath().MoveTo(-4, 0).LineTo(-4, -.1).LineTo(-.17, -.118).LineTo(-.125, -.092).LineTo(-.065, -.106).LineTo(.02, -.057).LineTo(.065, -.055).LineTo(.165, 0).ClosePath().Fill()
		s.SetFillColor(s.color(0x327c81, 0x544973)).BeginPath().MoveTo(-4, .009).LineTo(-4, -.06).LineTo(-.2, -.104).LineTo(-.082, -.083).LineTo(-.039, -.051).LineTo(.002, -.048).LineTo(.049, -.012).LineTo(.084, .006).Fill()
		for j := range 13 {
			v := float32(j)
			s.oval(s.color(0x306d72, 0x453b63), .08-.025*v, .008, .027, .013+.009*sin(v*4))
		}
		if side > 0 {
			s.poly4(core.RGB(0xfff6d5), xy{X: -.06, Y: -.046}, xy{X: -.047, Y: -.145}, xy{X: -.026, Y: -.145}, xy{X: -.014, Y: -.046})
			s.SetFillColor(core.RGB(0xe55942)).FillRect(-.052, -.112, .031, .022).FillRect(-.055, -.15, .037, .008)
			s.SetFillColor(core.RGB(0x283952)).FillRect(-.05, -.169, .027, .019)
			s.SetFillColor(core.RGB(0xffeb9b)).FillRect(-.045, -.165, .017, .014)
			s.poly3(core.RGB(0xcd4036), xy{X: -.056, Y: -.169}, xy{X: -.036, Y: -.184}, xy{X: -.017, Y: -.169})
		}
		s.Restore()
	}
	for i := range 155 {
		f := float32(i)
		q := float32((i*97)%157) / 157
		x := w*float32(i*43%151)/151 + h*.016*sin(.87*s.t+f) - s.pos.X*q*h*.025
		col := core.RGBA(0xffffff, .14+.1*sin(2*s.t+f))
		s.oval(col, x, y+h*q*q*.31, h*(.004+.05*q*q), h*(.0006+.001*q))
	}
	for i := range 74 {
		f := float32(i)
		q := f / 74
		cx := sun + h*(.04+.1*q)*sin(16*f+.63*s.t)
		cy := y + h*(q*q*.34+.001*sin(1.8*s.t+f))
		s.oval(core.RGBA(0xfffada, .59+.37*cos(f+s.t*2)), cx, cy, h*(.008+.006*sin(5*f+s.t)+q*.019), h*(.0008+.001*q))
	}
	// A sloop pitches around its waterline, with the hull and both sails on one mast.
	x := -3.3*min(1, w/h) + 1.5*sin(s.t*.11)
	p := s.project(x, 0, -13)
	scale := h * 3.2 / (s.pos.Z + 13)
	s.oval(core.RGBA(0x155367, .26), p.X, p.Y+scale*.02, scale*.45, scale*.048)
	s.Save().Translate(p.X, p.Y).Scale(scale, scale).Rotate(.038 * sin(s.t*1.3))
	s.SetFillColor(core.RGB(0x613943)).FillRect(-.035, -1.09, .014, 1)
	s.SetFillColor(core.RGB(0xfff7de)).BeginPath().MoveTo(-.055, -1.05).QuadTo(-.39, -.56, -.47, -.21).LineTo(-.055, -.18).Fill()
	s.SetFillColor(core.RGB(0xf4563f)).BeginPath().MoveTo(.006, -.96).QuadTo(.16, -.48, .42, -.23).QuadTo(.21, -.16, .006, -.18).Fill()
	s.poly4(core.RGB(0xffb04a), xy{X: .006, Y: -.41}, xy{X: .247, Y: -.45}, xy{X: .307, Y: -.36}, xy{X: .006, Y: -.31})
	s.poly4(core.RGB(0x243d54), xy{X: -.47, Y: -.11}, xy{X: .55, Y: -.13}, xy{X: .35}, xy{X: -.36})
	s.SetFillColor(core.RGB(0xfff5de)).FillRect(-.49, -.13, 1.04, .04)
	s.Restore()
}

func (s shore) sand() {
	h, w := s.h, s.w
	beach := s.project(s.pos.X, 0, -1).Y
	// Precompute the 129 strand samples once on the stack and reuse across all 4 nested crests.
	var xs, baseZ, waveZ [129]float32
	aspect := w / h
	zPlus1 := s.pos.Z + 1
	sy, cy := s.sinYaw, s.cosYaw
	for k := 0; k <= 128; k++ {
		u := float32(k) / 128
		slope := (u - .5) * aspect
		x := s.pos.X + zPlus1*(slope*cy+sy)/max(.18, cy-slope*sy)
		xs[k] = x
		baseZ[k] = -1 + .31*sin(.91*x) + .14*sin(2.42*x) + .044*sin(x*11)
		waveZ[k] = .25*sin(s.t*1.1+x*.61) + .035*sin(x*18+s.t)
	}
	colors := [4]core.Color{core.RGBA(0xffffff, .36), core.RGBA(0xffffff, .94), s.color(0xe9c393, 0xe99c72), s.color(0xffdd9f, 0xffc487)}
	starts := [4]float32{-.96, -.33, -.21, .44}
	// Nested, phase-shifted crests advance and retreat along the same gently scalloped strand.
	for i, col := range colors {
		start := starts[i]
		s.SetFillColor(col)
		if i == 3 {
			s.SetFillGradient(gradient(beach, h, col, s.color(0xffe8b7, 0xf5b284), s.color(0xf7c98b, 0xcf7770)))
		}
		s.BeginPath()
		for k := 0; k <= 128; k++ {
			z := baseZ[k] + start
			if i < 3 {
				z += waveZ[k]
			}
			y := s.project(xs[k], 0, z).Y
			if k == 0 {
				s.MoveTo(0, y)
			} else {
				s.LineTo(w*(float32(k)/128), y)
			}
		}
		s.LineTo(w, h).LineTo(0, h).ClosePath().Fill()
	}
	pebbleCol := core.RGBA(0xc2764a, .26)
	for i := range 360 {
		x := float32((i*71)%359)/10 - 18
		z := float32(i*127%331) / 65
		if z > s.pos.Z-.2 {
			continue
		}
		p := s.project(x, 0, z)
		if p.X < 0 || p.X > w || p.Y > h {
			continue
		}
		r := h * .018 / (s.pos.Z - z)
		s.oval(pebbleCol, p.X, p.Y, r*(1+sandPebbleCos[i]*.72), .29*r)
	}
}

// The stars and scallop shells sit in the sand, so walking towards the water leaves them behind.
func (s shore) tideline() {
	for i := range 16 {
		x := float32(i)*1.77 - 13.75
		z := float32(1.36) + .97*sin(float32(i)*2.1)
		p := s.project(x, 0, z)
		if p.X < -50 || p.X > s.w+50 || p.Y > s.h+50 {
			continue
		}
		r := s.h * .17 / (s.pos.Z - z)
		s.Save().Translate(p.X, p.Y).Scale(r, r*.62).Rotate(x)
		s.oval(core.RGBA(0x8a4232, .19), .08, .13, .89, .71)
		if i%3 == 0 {
			for range 5 {
				s.Rotate(math.Pi * 2 / 5)
				s.SetFillColor(s.color(0xec6746, 0xc54e53)).BeginPath().MoveTo(0, .2).LineTo(-.34, -.23).QuadTo(-.06, -1.72, .32, -.25).Fill()
				s.oval(core.RGB(0xffbd77), 0, -.46, .085, .094)
			}
		} else {
			s.SetFillColor(s.color(0xfff6dc, 0xffdfb6)).BeginPath().MoveTo(0, .68).LineTo(-.73, -.14).QuadTo(-.64, -1.28, .7, -.36).LineTo(.74, -.04).Fill()
			for k := -2; k <= 2; k++ {
				u := float32(k) * .22
				s.line(core.RGB(0xf6ae82), .066, xy{Y: .57}, xy{X: u, Y: -.5 + u*u})
			}
		}
		s.Restore()
	}
}
