package beach

import (
	"math"
	"math/bits"
	"slices"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

type xy = math3d.Vec2

// beachFrameGradients packs all 4 frame gradients and their 11 stops into a single allocation
// while remaining isolated per frame so multi-frame canvas pools never alias gradient pointers.
type beachFrameGradients struct {
	sky   core.CanvasGradient
	sun   core.CanvasGradient
	sea   core.CanvasGradient
	sand  core.CanvasGradient
	stops [11]core.GradientStop
}

type shore struct {
	*core.Drawing
	grads            *beachFrameGradients
	matrix           math3d.Mat4
	pos              point
	yaw              float32
	sinYaw, cosYaw   float32
	sin136t, cos136t float32
	w, h, t, horizon float32
	dusk             bool
}

type sandStrandCache struct {
	posX, posZ, yaw, aspect float32
	x                       [129]float32
	baseZ                   [129]float32
	sin61x, cos61x          [129]float32
	sin18x, cos18x          [129]float32
}

var lastSandStrand atomic.Pointer[sandStrandCache]

var (
	sandPebbleCos   [360]float32
	sandPebbleX     [360]float32
	sandPebbleZ     [360]float32
	seaRippleQ      [155]float32
	seaRippleU      [155]float32
	seaRippleSinF   [155]float32
	seaRippleCosF   [155]float32
	sparkleSinF     [74]float32
	sparkleCosF     [74]float32
	sparkleSin5F    [74]float32
	sparkleCos5F    [74]float32
	sparkleSin16F   [74]float32
	sparkleCos16F   [74]float32
	cloudYFactor    [8]float32
	cloudSizeFactor [8]float32
	cloudSinU       [8]float32
	cloudCosU       [8]float32
	birdSin3        [5]float32
	birdCos2        [5]float32
	birdSinF        [5]float32
	birdCosF        [5]float32
	birdSin2F       [5]float32
	birdCos2F       [5]float32
	tidelineZ       [16]float32
	palmLeafSinPi   [13]float32
	palmLeafSin268  [13]float32
	palmNotchSinPi  [13]float32
	palmNotchSin268 [13]float32
	palmFrondCos    [12]float32
	palmFrondSin    [12]float32
	palmFrondLen    [12]float32
	palmFrondDroop  [12]float32
	palmU           [13]float32
	palmUN          [13]float32
	palmCoconutU    [3]float32
	headlandBushRY  [13]float32
	parasolCos      [17]float32
	parasolSin      [17]float32
	starCos         [5]float32
	starSin         [5]float32
)

func init() {
	for i := range sandPebbleCos {
		sandPebbleCos[i] = cos(float32(i))
		sandPebbleX[i] = float32((i*71)%359)/10 - 18
		sandPebbleZ[i] = float32((i*127)%331) / 65
	}
	for i := range seaRippleQ {
		seaRippleQ[i] = float32((i*97)%157) / 157
		seaRippleU[i] = float32((i*43)%151) / 151
		sf, cf := math.Sincos(float64(i))
		seaRippleSinF[i] = float32(sf)
		seaRippleCosF[i] = float32(cf)
	}
	for i := range sparkleSinF {
		f := float64(i)
		sf, cf := math.Sincos(f)
		sparkleSinF[i], sparkleCosF[i] = float32(sf), float32(cf)
		s5, c5 := math.Sincos(5 * f)
		sparkleSin5F[i], sparkleCos5F[i] = float32(s5), float32(c5)
		s16, c16 := math.Sincos(16 * f)
		sparkleSin16F[i], sparkleCos16F[i] = float32(s16), float32(c16)
	}
	for i := range 8 {
		u := float32(i)
		cloudYFactor[i] = .067 + .132*(.5+.5*sin(u*2.88))
		cloudSizeFactor[i] = .038 + .024*cos(u*2.7)
		su, cu := math.Sincos(float64(u))
		cloudSinU[i], cloudCosU[i] = float32(su), float32(cu)
	}
	for i := range 5 {
		f := float32(i)
		birdSin3[i] = sin(3 * f)
		birdCos2[i] = cos(2 * f)
		sf, cf := math.Sincos(float64(f))
		birdSinF[i], birdCosF[i] = float32(sf), float32(cf)
		s2f, c2f := math.Sincos(float64(2 * f))
		birdSin2F[i], birdCos2F[i] = float32(s2f), float32(c2f)
	}
	for i := range 16 {
		tidelineZ[i] = float32(1.36) + .97*sin(float32(i)*2.1)
	}
	for j := 0; j <= 12; j++ {
		u := float32(j) / 12
		palmU[j] = u
		palmLeafSinPi[j] = sin(u * math.Pi)
		palmLeafSin268[j] = sin(2.68 * u)
		un := u - .046
		palmUN[j] = un
		palmNotchSinPi[j] = sin(un * math.Pi)
		palmNotchSin268[j] = sin(2.68 * un)
	}
	for i := range 3 {
		palmCoconutU[i] = .964 + .028*sin(float32(i)*4)
	}
	for j := range 13 {
		headlandBushRY[j] = .013 + .009*sin(float32(j)*4)
	}
	for i := range 12 {
		a := float32(i)*math.Pi/6 + .16
		palmFrondCos[i] = cos(a)
		palmFrondSin[i] = sin(a)
		palmFrondLen[i] = .52 + .11*sin(7*a)
		palmFrondDroop[i] = .45 + .32*cos(5*a)
	}
	for i := range 17 {
		a := float32(i-8) * math.Pi / 8
		parasolCos[i] = 1.28 * cos(a)
		parasolSin[i] = 1.28 * sin(a)
	}
	for k := range 5 {
		a := float32(k+1) * math.Pi * 2 / 5
		starCos[k] = cos(a)
		starSin[k] = sin(a)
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
	m := &s.matrix
	px := m[0]*x + m[4]*y + m[8]*z + m[12]
	py := m[1]*x + m[5]*y + m[9]*z + m[13]
	pw := m[3]*x + m[7]*y + m[11]*z + m[15]
	// Geometry outside the camera stays on its own side of the image plane.
	inv := 1 / max(.1, pw)
	return xy{X: (1 + px*inv) * s.w * .5, Y: (1 - py*inv) * s.h * .5}
}

func (s shore) projectGround(x, z float32) xy {
	m := &s.matrix
	px := m[0]*x + m[8]*z + m[12]
	py := m[1]*x + m[9]*z + m[13]
	pw := m[3]*x + m[11]*z + m[15]
	inv := 1 / max(.1, pw)
	return xy{X: (1 + px*inv) * s.w * .5, Y: (1 - py*inv) * s.h * .5}
}

func (s shore) projectGroundY(x, z float32) float32 {
	m := &s.matrix
	py := m[1]*x + m[9]*z + m[13]
	pw := m[3]*x + m[11]*z + m[15]
	return (1 - py/max(.1, pw)) * s.h * .5
}

// fillRect fills a rectangle directly without triggering Drawing.FillRect's path-preservation tracker.
func (s shore) fillRect(x, y, w, h float32) {
	s.BeginPath().Rect(x, y, w, h).Fill()
}

func (s shore) oval(c core.Color, x, y, rx, ry float32) {
	s.SetFillColor(c).BeginPath().Ellipse(x, y, rx, ry).Fill()
}

func (s shore) pathPoly3(a, b, d xy) {
	s.MoveTo(a.X, a.Y).LineTo(b.X, b.Y).LineTo(d.X, d.Y).ClosePath()
}

func (s shore) pathPoly4(a, b, d, e xy) {
	s.MoveTo(a.X, a.Y).LineTo(b.X, b.Y).LineTo(d.X, d.Y).LineTo(e.X, e.Y).ClosePath()
}

func (s shore) poly3(c core.Color, a, b, d xy) {
	s.SetFillColor(c).BeginPath()
	s.pathPoly3(a, b, d)
	s.Fill()
}

func (s shore) poly4(c core.Color, a, b, d, e xy) {
	s.SetFillColor(c).BeginPath()
	s.pathPoly4(a, b, d, e)
	s.Fill()
}

func (s shore) poly5(c core.Color, a, b, d, e, f xy) {
	s.SetFillColor(c).BeginPath().MoveTo(a.X, a.Y).LineTo(b.X, b.Y).LineTo(d.X, d.Y).LineTo(e.X, e.Y).LineTo(f.X, f.Y).ClosePath().Fill()
}

func (s shore) line(c core.Color, width float32, a, b xy) {
	s.SetStrokeColor(c).SetLineWidth(width).BeginPath().MoveTo(a.X, a.Y).LineTo(b.X, b.Y).Stroke()
}

func setLinear3(dst *core.CanvasGradient, stops []core.GradientStop, top, bottom float32, a, b, c core.Color) *core.CanvasGradient {
	stops[0] = core.GradientStop{Color: a}
	stops[1] = core.GradientStop{Offset: .58, Color: b}
	stops[2] = core.GradientStop{Offset: 1, Color: c}
	*dst = core.CanvasGradient{Y1: top, Y2: bottom, Stops: stops[:3:3]}
	return dst
}

// estimatedBeachOps is the steady-state DrawOp count for a full frame; pre-growing avoids slice doubling on cold frames and is a no-op on pooled drawings.
const estimatedBeachOps = 4400

func draw(d *core.Drawing, w, h float32, visitor walk, t float32, dusk bool) {
	d.Ops = slices.Grow(d.Ops, estimatedBeachOps)
	sy, cy := sin(visitor.yaw), cos(visitor.yaw)
	s136, c136 := math.Sincos(float64(t * 1.36))
	vp, pos := visitor.viewProj(w, h, sy, cy)
	s := shore{Drawing: d, grads: new(beachFrameGradients), matrix: vp, pos: pos, yaw: visitor.yaw, sinYaw: sy, cosYaw: cy, sin136t: float32(s136), cos136t: float32(c136), w: w, h: h, t: t, dusk: dusk}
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
	s.SetFillGradient(setLinear3(&s.grads.sky, s.grads.stops[0:3], 0, sea, s.color(0x4bb3d8, 0x62568f), s.color(0x94e0ed, 0xf08479), s.color(0xfff4cf, 0xffd78d)))
	s.fillRect(0, 0, w, sea+1)
	x := w*.64 - s.pos.X*h*.006 - h*s.sinYaw
	y := sea - h*.158
	if s.dusk {
		y = sea - h*.043
	}
	radius := min(h, w*1.5) * .056
	s.grads.stops[3] = core.GradientStop{Color: core.RGBA(0xfff9ae, .78)}
	s.grads.stops[4] = core.GradientStop{Offset: 1, Color: core.RGBA(0xffe78c, 0)}
	s.grads.sun = core.CanvasGradient{Radial: true, X1: x, Y1: y, X2: x, Y2: y, R2: h * .28, Stops: s.grads.stops[3:5:5]}
	s.SetFillGradient(&s.grads.sun)
	s.fillRect(0, 0, w, sea)
	s.oval(core.RGB(0xfffbd9), x, y, radius, radius)
	cloudLight := s.color(0xfffef0, 0xffcba3)
	cloudShade := s.color(0xe1f5ea, 0xf7a88f)
	minHW := min(h, w*.86)
	scT, ccT := math.Sincos(float64(.048 * s.t))
	sinCT, cosCT := float32(scT), float32(ccT)
	for i := range 8 {
		u := float32(i)
		cx := w*(u*.193-.13) + h*(.03*(sinCT*cloudCosU[i]+cosCT*cloudSinU[i])-s.pos.X*.008-s.sinYaw)
		sz := minHW * cloudSizeFactor[i]
		if cx+2.15*sz < 0 || cx-2.05*sz > w {
			continue
		}
		cy := sea - h*cloudYFactor[i]
		s.SetFillColor(cloudLight).BeginPath().
			MoveTo(cx-2*sz, cy).
			QuadTo(cx-1.9*sz, cy-.3*sz, cx-1.25*sz, cy-.26*sz).
			CubicTo(cx-1.23*sz, cy-.62*sz, cx-.94*sz, cy-.84*sz, cx-.62*sz, cy-.73*sz).
			CubicTo(cx-.49*sz, cy-1.65*sz, cx+.72*sz, cy-1.38*sz, cx+.63*sz, cy-.51*sz).
			QuadTo(cx+sz, cy-.7*sz, cx+1.18*sz, cy-.24*sz).
			QuadTo(cx+1.73*sz, cy-.3*sz, cx+2.1*sz, cy).
			ClosePath().Fill()
		s.SetFillColor(cloudShade).BeginPath().
			MoveTo(cx-1.68*sz, cy).
			QuadTo(cx-.5*sz, cy-.12*sz, cx+.23*sz, cy-.59*sz).
			QuadTo(cx+.06*sz, cy-.29*sz, cx+.81*sz, cy-.34*sz).
			LineTo(cx+1.56*sz, cy).
			Fill()
	}
	// Batch all 5 birds into a single same-color path without Save/Restore transforms.
	s.SetFillColor(s.color(0x275464, 0x473353)).BeginPath()
	drift := .11*sin(s.t*.08) - s.pos.X*.009 - s.sinYaw
	sb6, cb6 := math.Sincos(float64(.6 * s.t))
	sinB6, cosB6 := float32(sb6), float32(cb6)
	sb3, cb3 := math.Sincos(float64(s.t * 3))
	sinB3, cosB3 := float32(sb3), float32(cb3)
	for i := range 5 {
		f := float32(i)
		bx := w*.4 + h*(.061*f-.1+drift)
		by := h * (.16 + .027*birdSin3[i] + .013*(sinB6*birdCosF[i]+cosB6*birdSinF[i]))
		k := h * (.009 + .005*birdCos2[i])
		flap := (.42 + .26*(sinB3*birdCos2F[i]+cosB3*birdSin2F[i])) * k
		s.MoveTo(bx-k, by-flap).
			QuadTo(bx-.34*k, by-flap, bx, by-.1*k).
			QuadTo(bx+.38*k, by-flap, bx+k, by-flap).
			QuadTo(bx+.27*k, by-flap*.55, bx, by+.19*k).
			ClosePath()
	}
	s.Fill()
	return x
}

func (s shore) sea(sun float32) {
	h, w, y := s.h, s.w, s.horizon
	s.SetFillGradient(setLinear3(&s.grads.sea, s.grads.stops[5:8], y, h*.72, s.color(0x1685ad, 0x64588e), s.color(0x1dc8c1, 0xc07b94), s.color(0xacedd4, 0xffc6a1)))
	s.fillRect(0, y, w, h-y)
	// Headlands on opposite sides of the mouth of the bay.
	bushCol := s.color(0x306d72, 0x453b63)
	for _, side := range [2]float32{-1, 1} {
		ox := w*(.5+side*.32) - s.pos.X*h*.012 - h*s.sinYaw
		s.Save().Translate(ox, y).Scale(-side*min(h, w*.84), min(h, w*.84))
		s.SetFillColor(s.color(0x63abb2, 0x77628c)).BeginPath().MoveTo(-4, 0).LineTo(-4, -.1).LineTo(-.17, -.118).LineTo(-.125, -.092).LineTo(-.065, -.106).LineTo(.02, -.057).LineTo(.065, -.055).LineTo(.165, 0).ClosePath().Fill()
		s.SetFillColor(s.color(0x327c81, 0x544973)).BeginPath().MoveTo(-4, .009).LineTo(-4, -.06).LineTo(-.2, -.104).LineTo(-.082, -.083).LineTo(-.039, -.051).LineTo(.002, -.048).LineTo(.049, -.012).LineTo(.084, .006).Fill()
		s.SetFillColor(bushCol).BeginPath()
		for j := range 13 {
			s.Ellipse(.08-.025*float32(j), .008, .027, headlandBushRY[j])
		}
		s.Fill()
		if side > 0 {
			s.poly4(core.RGB(0xfff6d5), xy{X: -.06, Y: -.046}, xy{X: -.047, Y: -.145}, xy{X: -.026, Y: -.145}, xy{X: -.014, Y: -.046})
			s.SetFillColor(core.RGB(0xe55942)).BeginPath().Rect(-.052, -.112, .031, .022).Rect(-.055, -.15, .037, .008).Fill()
			s.SetFillColor(core.RGB(0x283952))
			s.fillRect(-.05, -.169, .027, .019)
			s.SetFillColor(core.RGB(0xffeb9b))
			s.fillRect(-.045, -.165, .017, .014)
			s.poly3(core.RGB(0xcd4036), xy{X: -.056, Y: -.169}, xy{X: -.036, Y: -.184}, xy{X: -.017, Y: -.169})
		}
		s.Restore()
	}
	// Group visible sea ripples by exact RGBA color (alpha quantized to uint8) into one path per distinct alpha.
	// Head stores index+1 so zero-initialization means empty.
	// Precompute time trig values once and use sin(a+b) = sin(a)cos(b)+cos(a)sin(b) to avoid 600+ math.Sin calls per frame.
	s87t, c87t := math.Sincos(float64(.87 * s.t))
	sin87t, cos87t := float32(s87t), float32(c87t)
	s2t, c2t := math.Sincos(float64(2 * s.t))
	sin2t, cos2t := float32(s2t), float32(c2t)
	var (
		ripHead [64]int16
		ripCol  [64]core.Color
		ripMask uint64
		ripNext [155]int16
		ripX    [155]float32
		ripY    [155]float32
		ripRX   [155]float32
		ripRY   [155]float32
	)
	for i := 154; i >= 0; i-- {
		q := seaRippleQ[i]
		qq := q * q
		rx := h * (.004 + .05*qq)
		sf, cf := seaRippleSinF[i], seaRippleCosF[i]
		cx := w*seaRippleU[i] + h*.016*(sin87t*cf+cos87t*sf) - s.pos.X*q*h*.025
		if cx+rx < 0 || cx-rx > w {
			continue
		}
		ry := h * (.0006 + .001*q)
		cy := y + h*qq*.31
		if cy-ry > h || cy+ry < 0 {
			continue
		}
		ripX[i], ripY[i], ripRX[i], ripRY[i] = cx, cy, rx, ry
		col := core.RGBA(0xffffff, .14+.1*(sin2t*cf+cos2t*sf))
		// Alpha for 0.04..0.24 is in [10, 62]; mask keeps indexing bounds-safe.
		bucket := uint(uint8(col)) & 63
		ripCol[bucket] = col
		ripNext[i] = ripHead[bucket]
		ripHead[bucket] = int16(i + 1)
		ripMask |= 1 << bucket
	}
	for m := ripMask; m != 0; m &= m - 1 {
		b := bits.TrailingZeros64(m)
		head := ripHead[b]
		s.SetFillColor(ripCol[b]).BeginPath()
		for head != 0 {
			idx := head - 1
			s.Ellipse(ripX[idx], ripY[idx], ripRX[idx], ripRY[idx])
			head = ripNext[idx]
		}
		s.Fill()
	}
	// Group visible sun sparkles by exact RGBA color (alpha quantized to uint8) into one path per distinct alpha.
	sT, cT := math.Sincos(float64(s.t))
	sinT, cosT := float32(sT), float32(cT)
	s63t, c63t := math.Sincos(float64(.63 * s.t))
	sin63t, cos63t := float32(s63t), float32(c63t)
	s18t, c18t := math.Sincos(float64(1.8 * s.t))
	sin18t, cos18t := float32(s18t), float32(c18t)
	var (
		spkHead [256]int16
		spkCol  [256]core.Color
		spkMask [4]uint64
		spkNext [74]int16
		spkX    [74]float32
		spkY    [74]float32
		spkRX   [74]float32
		spkRY   [74]float32
	)
	for i := 73; i >= 0; i-- {
		q := float32(i) / 74
		rx := h * (.008 + .006*(sparkleSin5F[i]*cosT+sparkleCos5F[i]*sinT) + q*.019)
		cx := sun + h*(.04+.1*q)*(sparkleSin16F[i]*cos63t+sparkleCos16F[i]*sin63t)
		if cx+rx < 0 || cx-rx > w {
			continue
		}
		ry := h * (.0008 + .001*q)
		sf, cf := sparkleSinF[i], sparkleCosF[i]
		cy := y + h*(q*q*.34+.001*(sin18t*cf+cos18t*sf))
		if cy-ry > h || cy+ry < 0 {
			continue
		}
		spkX[i], spkY[i], spkRX[i], spkRY[i] = cx, cy, rx, ry
		col := core.RGBA(0xfffada, .59+.37*(cf*cos2t-sf*sin2t))
		bucket := uint(uint8(col))
		spkCol[bucket] = col
		spkNext[i] = spkHead[bucket]
		spkHead[bucket] = int16(i + 1)
		spkMask[bucket>>6] |= 1 << (bucket & 63)
	}
	for wIdx := range 4 {
		base := wIdx << 6
		for m := spkMask[wIdx]; m != 0; m &= m - 1 {
			b := base + bits.TrailingZeros64(m)
			head := spkHead[b]
			s.SetFillColor(spkCol[b]).BeginPath()
			for head != 0 {
				idx := head - 1
				s.Ellipse(spkX[idx], spkY[idx], spkRX[idx], spkRY[idx])
				head = spkNext[idx]
			}
			s.Fill()
		}
	}
	// A sloop pitches around its waterline, with the hull and both sails on one mast.
	x := -3.3*min(1, w/h) + 1.5*sin(s.t*.11)
	p := s.project(x, 0, -13)
	scale := h * 3.2 / (s.pos.Z + 13)
	s.oval(core.RGBA(0x155367, .26), p.X, p.Y+scale*.02, scale*.45, scale*.048)
	s.Save().Translate(p.X, p.Y).Scale(scale, scale).Rotate(.038 * sin(s.t*1.3))
	s.SetFillColor(core.RGB(0x613943))
	s.fillRect(-.035, -1.09, .014, 1)
	s.SetFillColor(core.RGB(0xfff7de)).BeginPath().MoveTo(-.055, -1.05).QuadTo(-.39, -.56, -.47, -.21).LineTo(-.055, -.18).Fill()
	s.SetFillColor(core.RGB(0xf4563f)).BeginPath().MoveTo(.006, -.96).QuadTo(.16, -.48, .42, -.23).QuadTo(.21, -.16, .006, -.18).Fill()
	s.poly4(core.RGB(0xffb04a), xy{X: .006, Y: -.41}, xy{X: .247, Y: -.45}, xy{X: .307, Y: -.36}, xy{X: .006, Y: -.31})
	s.poly4(core.RGB(0x243d54), xy{X: -.47, Y: -.11}, xy{X: .55, Y: -.13}, xy{X: .35}, xy{X: -.36})
	s.SetFillColor(core.RGB(0xfff5de))
	s.fillRect(-.49, -.13, 1.04, .04)
	s.Restore()
}

func (s shore) sand() {
	h, w := s.h, s.w
	beach := s.projectGroundY(s.pos.X, -1)
	// Cache the camera-dependent 129 strand samples and trig terms so animation frames at rest avoid 645 math.Sin calls.
	aspect := w / h
	sc := lastSandStrand.Load()
	if sc == nil || sc.posX != s.pos.X || sc.posZ != s.pos.Z || sc.yaw != s.yaw || sc.aspect != aspect {
		built := &sandStrandCache{posX: s.pos.X, posZ: s.pos.Z, yaw: s.yaw, aspect: aspect}
		zPlus1 := s.pos.Z + 1
		sy, cy := s.sinYaw, s.cosYaw
		for k := 0; k <= 128; k++ {
			u := float32(k) * (1.0 / 128)
			slope := (u - .5) * aspect
			x := s.pos.X + zPlus1*(slope*cy+sy)/max(.18, cy-slope*sy)
			built.x[k] = x
			built.baseZ[k] = -1 + .31*sin(.91*x) + .14*sin(2.42*x) + .044*sin(x*11)
			s61, c61 := math.Sincos(float64(x * .61))
			built.sin61x[k], built.cos61x[k] = float32(s61), float32(c61)
			s18, c18 := math.Sincos(float64(x * 18))
			built.sin18x[k], built.cos18x[k] = float32(s18), float32(c18)
		}
		lastSandStrand.Store(built)
		sc = built
	}
	s11t, c11t := math.Sincos(float64(s.t * 1.1))
	sin11t, cos11t := float32(s11t), float32(c11t)
	sT, cT := math.Sincos(float64(s.t))
	sinT, cosT := float32(sT), float32(cT)
	var pyBase, pwBase, waveZ [129]float32
	m := &s.matrix
	m1, m9, m13 := m[1], m[9], m[13]
	m3, m11, m15 := m[3], m[11], m[15]
	halfH := h * .5
	stepX := w * (1.0 / 128)
	for k := 0; k <= 128; k++ {
		x := sc.x[k]
		pyBase[k] = m1*x + m13
		pwBase[k] = m3*x + m15
		waveZ[k] = .25*(sin11t*sc.cos61x[k]+cos11t*sc.sin61x[k]) + .035*(sc.sin18x[k]*cosT+sc.cos18x[k]*sinT)
	}
	baseZ := &sc.baseZ
	colors := [4]core.Color{core.RGBA(0xffffff, .36), core.RGBA(0xffffff, .94), s.color(0xe9c393, 0xe99c72), s.color(0xffdd9f, 0xffc487)}
	starts := [4]float32{-.96, -.33, -.21, .44}
	// Nested, phase-shifted crests advance and retreat along the same gently scalloped strand.
	for i, col := range colors {
		start := starts[i]
		if i == 3 {
			s.SetFillGradient(setLinear3(&s.grads.sand, s.grads.stops[8:11], beach, h, col, s.color(0xffe8b7, 0xf5b284), s.color(0xf7c98b, 0xcf7770)))
		} else {
			s.SetFillColor(col)
		}
		s.BeginPath()
		for k := 0; k <= 128; k++ {
			z := baseZ[k] + start
			if i < 3 {
				z += waveZ[k]
			}
			y := (1 - (pyBase[k]+m9*z)/max(.1, pwBase[k]+m11*z)) * halfH
			if k == 0 {
				s.MoveTo(0, y)
			} else {
				s.LineTo(stepX*float32(k), y)
			}
		}
		s.LineTo(w, h).LineTo(0, h).ClosePath().Fill()
	}
	// Batch all visible sand pebbles into one single-color path.
	s.SetFillColor(core.RGBA(0xc2764a, .26)).BeginPath()
	maxZ := s.pos.Z - .2
	hScale := h * .018
	for i := range 360 {
		z := sandPebbleZ[i]
		if z > maxZ {
			continue
		}
		p := s.projectGround(sandPebbleX[i], z)
		if p.X < 0 || p.X > w || p.Y > h {
			continue
		}
		r := hScale / (s.pos.Z - z)
		s.Ellipse(p.X, p.Y, r*(1+sandPebbleCos[i]*.72), .29*r)
	}
	s.Fill()
}

// The stars and scallop shells sit in the sand, so walking towards the water leaves them behind.
func (s shore) tideline() {
	shadowCol := core.RGBA(0x8a4232, .19)
	armCol := s.color(0xec6746, 0xc54e53)
	dotCol := core.RGB(0xffbd77)
	shellCol := s.color(0xfff6dc, 0xffdfb6)
	ribCol := core.RGB(0xf6ae82)
	for i := range 16 {
		x := float32(i)*1.77 - 13.75
		z := tidelineZ[i]
		p := s.projectGround(x, z)
		if p.X < -50 || p.X > s.w+50 || p.Y > s.h+50 {
			continue
		}
		r := s.h * .17 / (s.pos.Z - z)
		s.Save().Translate(p.X, p.Y).Scale(r, r*.62).Rotate(x)
		s.oval(shadowCol, .08, .13, .89, .71)
		if i%3 == 0 {
			// Batch all 5 rotated starfish arms into one path, then all 5 dots into one path.
			s.SetFillColor(armCol).BeginPath()
			for k := range 5 {
				c, sn := starCos[k], starSin[k]
				s.MoveTo(-.2*sn, .2*c).
					LineTo(-.34*c+.23*sn, -.34*sn-.23*c).
					QuadTo(-.06*c+1.72*sn, -.06*sn-1.72*c, .32*c+.25*sn, .32*sn-.25*c).
					ClosePath()
			}
			s.Fill()
			s.SetFillColor(dotCol).BeginPath()
			for k := range 5 {
				c, sn := starCos[k], starSin[k]
				s.Ellipse(.46*sn, -.46*c, .089, .089)
			}
			s.Fill()
		} else {
			s.SetFillColor(shellCol).BeginPath().MoveTo(0, .68).LineTo(-.73, -.14).QuadTo(-.64, -1.28, .7, -.36).LineTo(.74, -.04).Fill()
			s.SetStrokeColor(ribCol).SetLineWidth(.066).BeginPath()
			for k := -2; k <= 2; k++ {
				u := float32(k) * .22
				s.MoveTo(0, .57).LineTo(u, -.5+u*u)
			}
			s.Stroke()
		}
		s.Restore()
	}
}
