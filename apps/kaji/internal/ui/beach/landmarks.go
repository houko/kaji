package beach

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

func (s shore) pier() {
	if s.project(-9, 0, -14).X < 0 && s.project(-9, 0, 0).X < 0 {
		return
	}
	dark, wood := s.color(0x784737, 0x52354b), s.color(0xca8052, 0x9b5260)
	topReg, topAlt := s.color(0xf5ba78, 0xff986e), s.color(0xe4a069, 0xe58062)
	ropeCol := core.RGB(0xffde99)
	// Batch visible planks within each 4-plank bay while preserving exact back-to-front ordering around posts at i%4==0.
	for bay := 5; bay >= 0; bay-- {
		lo := bay * 4
		var vis [4]bool
		var pFL, pFR, pBL, pBR, pDL, pDR [4]xy
		anyVis := false
		for idx := range 4 {
			i := lo + idx
			z := float32(i) * -.55
			x := -10 + .24*z
			fl := s.project(x-1.02, .13, z)
			fr := s.project(x+1.02, .13, z)
			br := s.project(x+.89, .13, z-.52)
			bl := s.project(x-1.15, .13, z-.52)
			if max(fl.X, fr.X, bl.X, br.X) < 0 || min(fl.X, fr.X, bl.X, br.X) > s.w {
				continue
			}
			vis[idx] = true
			anyVis = true
			pFL[idx], pFR[idx], pBR[idx], pBL[idx] = fl, fr, br, bl
			pDL[idx] = s.project(x-1, .03, z)
			pDR[idx] = s.project(x+1, .03, z)
		}
		if anyVis {
			s.SetFillColor(dark).BeginPath()
			for idx := 3; idx >= 0; idx-- {
				if !vis[idx] {
					continue
				}
				i := lo + idx
				z := float32(i) * -.55
				x := -10 + .24*z
				s.pathPoly4(s.project(x-1, .13, z), s.project(x+1, .13, z), pDR[idx], pDL[idx])
			}
			s.Fill()
			hasReg, hasAlt := false, false
			for idx := 3; idx >= 0; idx-- {
				if vis[idx] {
					if (lo+idx)%3 == 0 {
						hasAlt = true
					} else {
						hasReg = true
					}
				}
			}
			if hasReg {
				s.SetFillColor(topReg).BeginPath()
				for idx := 3; idx >= 0; idx-- {
					if !vis[idx] || (lo+idx)%3 == 0 {
						continue
					}
					s.pathPoly4(pFL[idx], pFR[idx], pBR[idx], pBL[idx])
				}
				s.Fill()
			}
			if hasAlt {
				s.SetFillColor(topAlt).BeginPath()
				for idx := 3; idx >= 0; idx-- {
					if !vis[idx] || (lo+idx)%3 != 0 {
						continue
					}
					s.pathPoly4(pFL[idx], pFR[idx], pBR[idx], pBL[idx])
				}
				s.Fill()
			}
		}

		i := lo
		z := float32(i) * -.55
		x := -10 + .24*z
		top := topReg
		if i%3 == 0 {
			top = topAlt
		}
		for _, side := range [2]float32{-1, 1} {
			cx := x + side*.96
			upper := s.project(cx, .96, z)
			width := s.h * .078 / (s.pos.Z - z)
			var prev xy
			hasPrev := false
			if i > 0 {
				prev = s.project(cx+.528, .76, z+2.2)
				hasPrev = max(prev.X, upper.X)+2*width >= 0 && min(prev.X, upper.X)-2*width <= s.w
			}
			postVis := upper.X+2*width >= 0 && upper.X-2*width <= s.w
			if hasPrev {
				s.SetLineWidth(width*.43).SetStrokeColor(dark).BeginPath().MoveTo(prev.X, prev.Y).QuadTo((prev.X+upper.X)/2, prev.Y+width*8, upper.X, upper.Y+width*2.4).Stroke()
			}
			if !postVis {
				continue
			}
			s.line(dark, 2*width, s.project(cx, -.02, z), upper)
			s.line(wood, width, s.project(cx-.038, .12, z), s.project(cx-.038, .96, z))
			s.oval(top, upper.X, upper.Y, width, width*.36)
			s.SetStrokeColor(ropeCol).SetLineWidth(width * .36).BeginPath()
			for k := range 3 {
				y := float32(.73) + float32(k)*.04
				a, b := s.project(cx-.092, y, z), s.project(cx+.092, y, z)
				s.MoveTo(a.X, a.Y).LineTo(b.X, b.Y)
			}
			s.Stroke()
		}
	}
}

// Hut faces and posts are projected independently so the visible side changes as the camera walks past.
func (s shore) huts() {
	if s.project(7, 0, -2).X > s.w && s.project(7, 0, 0).X > s.w {
		return
	}
	walls := [3]core.Color{s.color(0x1a999b, 0x5c627f), s.color(0xfa7057, 0xd75651), s.color(0xf4b53c, 0xd67e42)}
	shades := [3]core.Color{s.color(0x126971, 0x453d66), s.color(0xc8443f, 0x923852), s.color(0xdb7f2f, 0x984641)}
	trim := s.color(0xfff7d9, 0xffd49b)
	roofCol := s.color(0x355069, 0x352c48)
	shadowCol := core.RGBA(0x73444c, .25)
	plankCol := core.RGBA(0x512745, .18)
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
		leftX := min(s.project(x-.97, 1.88, -.15).X, s.project(x-.84, 0, -.15).X, s.project(x-.97, 1.84, -1.88).X)
		rightX := max(s.project(x+1.75, 0, .95).X, s.project(x+.97, 1.88, -.15).X, s.project(x+.97, 1.84, -1.88).X)
		if rightX < 0 || leftX > s.w {
			continue
		}
		wall, shade := walls[i], shades[i]
		s.poly4(shadowCol, s.project(x-.8, 0, -.15), s.project(x+.83, 0, -.15), s.project(x+1.75, 0, .95), s.project(x-.16, 0, .95))
		s.SetStrokeColor(shade).SetLineWidth(s.h * .019).BeginPath()
		for _, side := range [2]float32{-.73, .73} {
			a, b := s.project(x+side, 0, -.15), s.project(x+side, .36, -.15)
			s.MoveTo(a.X, a.Y).LineTo(b.X, b.Y)
		}
		s.Stroke()
		side := float32(.81)
		if x > s.pos.X {
			side = -side
		}
		s.poly4(shade, s.project(x+side, .25, -.15), s.project(x+side, 1.92, -.15), s.project(x+side, 1.92, -1.75), s.project(x+side, .25, -1.75))
		roof := side * 1.2
		s.poly4(roofCol, s.project(x, 2.65, -.15), s.project(x+roof, 1.84, -.15), s.project(x+roof, 1.84, -1.88), s.project(x, 2.65, -1.88))
		s.poly5(wall, s.project(x-.81, .25, -.15), s.project(x+.81, .25, -.15), s.project(x+.81, 1.92, -.15), s.project(x, 2.6, -.15), s.project(x-.81, 1.92, -.15))
		s.poly4(trim, s.project(x-.84, .2, -.15), s.project(x+.84, .2, -.15), s.project(x+.84, .3, -.15), s.project(x-.84, .3, -.15))
		s.SetStrokeColor(plankCol).SetLineWidth(1.8).BeginPath()
		for j := range 9 {
			a := float32(j)*.19 - .76
			p0, p1 := s.project(x+a, .3, -.15), s.project(x+a, 1.91, -.15)
			s.MoveTo(p0.X, p0.Y).LineTo(p1.X, p1.Y)
		}
		s.Stroke()
		s.poly4(trim, s.project(x-.49, .3, -.15), s.project(x+.49, .3, -.15), s.project(x+.49, 1.83, -.15), s.project(x-.49, 1.83, -.15))
		s.poly4(shade, s.project(x-.4, .3, -.15), s.project(x+.4, .3, -.15), s.project(x+.4, 1.74, -.15), s.project(x-.4, 1.74, -.15))
		s.SetStrokeColor(wall).SetLineWidth(s.h * .006).BeginPath()
		for j := range 5 {
			y := 1.2 + float32(j)*.091
			p0, p1 := s.project(x-.31, y, -.15), s.project(x+.31, y, -.15)
			s.MoveTo(p0.X, p0.Y).LineTo(p1.X, p1.Y)
		}
		s.Stroke()
		b := s.project(x+.3, .91, -.15)
		s.oval(trim, b.X, b.Y, s.h*.007, s.h*.007)
		s.SetFillColor(trim).BeginPath()
		topGable := s.project(x, 2.69, -.15)
		botGable := s.project(x, 2.55, -.15)
		for _, a := range [2]float32{-.97, .97} {
			s.pathPoly4(topGable, s.project(x+a, 1.88, -.15), s.project(x+a, 1.75, -.15), botGable)
		}
		s.Fill()
		b = s.project(x, 2.12, -.15)
		r := s.h * .119 / s.pos.Z
		s.oval(trim, b.X, b.Y, r, r)
		s.oval(shade, b.X, b.Y, r*.68, r*.68)
	}
}

func (s shore) parasol(x, z float32) {
	if s.project(x+1.5, 0, z-1.4).X < 0 || s.project(x-1.5, 0, z-1.4).X > s.w {
		return
	}
	r := s.h / (s.pos.Z - z)
	shadow := s.project(x+.72, 0, z+.48)
	s.oval(core.RGBA(0x7d4954, .22), shadow.X, shadow.Y, 1.27*r, .43*r)
	pole := s.color(0x974634, 0x653347)
	ivory := s.color(0xfff9d7, 0xffdaaa)
	teal := s.color(0x16978d, 0x4b5169)
	s.poly4(core.RGBA(0x6a4843, .22), s.project(x-.89, 0, z+.25), s.project(x-.1, 0, z+.25), s.project(x+.4, 0, z+1.1), s.project(x-.52, 0, z+1.1))
	s.line(pole, r*.044, s.project(x, 0, z), s.project(x, 2.46, z))
	s.line(ivory, r*.012, s.project(x-.01, 0, z), s.project(x-.01, 2.46, z))
	// Batch chair frame struts by stroke width.
	s.SetStrokeColor(pole).SetLineWidth(r * .045).BeginPath()
	for _, side := range [2]float32{-.38, .38} {
		x1 := x - .55 + side
		a, b := s.project(x1, .015, z+.25), s.project(x1, .68, z+1.08)
		s.MoveTo(a.X, a.Y).LineTo(b.X, b.Y)
	}
	s.Stroke()
	s.SetLineWidth(r * .046).BeginPath()
	for _, side := range [2]float32{-.38, .38} {
		x1 := x - .55 + side
		a, b := s.project(x1, .015, z+1.05), s.project(x1, 1.04, z+.08)
		s.MoveTo(a.X, a.Y).LineTo(b.X, b.Y)
	}
	s.Stroke()
	// Stripes run down the sloping canvas and across the seat of the deck chair; batch each alternating color.
	for parity := range 2 {
		c := teal
		if parity == 1 {
			c = ivory
		}
		s.SetFillColor(c).BeginPath()
		for i := parity; i < 9; i += 2 {
			a := x - .89 + float32(i)*.076
			a2 := a + .079
			p0, p1 := s.project(a, 1.02, z+.09), s.project(a2, 1.02, z+.09)
			p2, p3 := s.project(a2, .34, z+.68), s.project(a, .34, z+.68)
			p4, p5 := s.project(a2, .46, z+1.08), s.project(a, .46, z+1.08)
			s.pathPoly4(p0, p1, p2, p3)
			s.pathPoly4(p3, p2, p4, p5)
		}
		s.Fill()
	}
	tip := s.project(x, 2.38, z)
	redCol := s.color(0xf3553e, 0xdf4352)
	redEdge := s.color(0xbc3833, 0x9a3246)
	ivoryEdge := s.color(0xe9c299, 0xd99870)
	var rim [17]xy
	for i := range 17 {
		rim[i] = s.project(x+parasolCos[i], 1.78, z+parasolSin[i])
	}
	// Draw back half (-8..-1) before front half (0..7) for 3D occlusion, batching each alternating color.
	for half := range 2 {
		start := half * 8
		for parity := range 2 {
			edge := redEdge
			if parity == 1 {
				edge = ivoryEdge
			}
			s.SetFillColor(edge).BeginPath()
			for j := parity; j < 8; j += 2 {
				left, right := rim[start+j], rim[start+j+1]
				s.MoveTo(left.X, left.Y).LineTo(right.X, right.Y).QuadTo((left.X+right.X)*.5, (left.Y+right.Y)*.5+.27*r, left.X, left.Y).ClosePath()
			}
			s.Fill()
		}
		for parity := range 2 {
			col := redCol
			if parity == 1 {
				col = ivory
			}
			s.SetFillColor(col).BeginPath()
			for j := parity; j < 8; j += 2 {
				s.pathPoly3(tip, rim[start+j], rim[start+j+1])
			}
			s.Fill()
		}
	}
	knob := s.project(x, 2.4, z)
	s.oval(ivory, knob.X, knob.Y, r*.047, r*.047)
}

func (s shore) palm(x, z, height, lean float32) {
	foot := s.projectGround(x, z)
	scale := s.h / (s.pos.Z - z)
	if foot.X < -4*scale || foot.X > s.w+4*scale {
		return
	}
	s.oval(core.RGBA(0x744545, .22), foot.X, foot.Y, scale*.57, scale*.13)
	// Precompute shared visible trunk segment corners once on the stack for all 3 trunk passes.
	var tU, tV [18][2]xy
	var tSunL, tSunTopL [18]xy
	var tVis [18]bool
	anyTrunk := false
	for i := range 18 {
		u := float32(i) / 18
		v := u + .06
		ux, uz := x+lean*u*u, z-.46*u
		vx, vz := x+lean*v*v, z-.46*v
		ur, vr := .18-.099*u, .18-.099*v
		uh, vh := u*height, v*height
		u0 := s.project(ux-ur, uh, uz)
		u1 := s.project(ux+ur, uh, uz)
		v0 := s.project(vx-1.05*vr, vh, vz)
		v1 := s.project(vx+1.05*vr, vh, vz)
		if max(u0.X, u1.X, v0.X, v1.X) < 0 || min(u0.X, u1.X, v0.X, v1.X) > s.w || max(u0.Y, u1.Y, v0.Y, v1.Y) < 0 || min(u0.Y, u1.Y, v0.Y, v1.Y) > s.h {
			continue
		}
		tVis[i] = true
		anyTrunk = true
		tU[i][0], tU[i][1] = u0, u1
		tV[i][0], tV[i][1] = v0, v1
		tSunL[i] = s.project(ux-.05*ur, uh, uz)
		tSunTopL[i] = s.project(vx+.19*vr, vh, vz)
	}
	// Batch visible trunk dark silhouette, sunlit face, and bark rings into 3 single-color paths.
	if anyTrunk {
		s.SetFillColor(s.color(0x8b5137, 0x502f42)).BeginPath()
		for i := range 18 {
			if tVis[i] {
				s.pathPoly4(tU[i][0], tV[i][0], tV[i][1], tU[i][1])
			}
		}
		s.Fill()
		s.SetFillColor(s.color(0xc78048, 0x965047)).BeginPath()
		for i := range 18 {
			if !tVis[i] {
				continue
			}
			u := float32(i) / 18
			v := u + .06
			vx, vz := x+lean*v*v, z-.46*v
			vr := .18 - .099*v
			vh := v * height
			s.pathPoly4(tSunL[i], tSunTopL[i], s.project(vx+vr, vh, vz), tU[i][1])
		}
		s.Fill()
		s.SetFillColor(s.color(0x643c33, 0x3a2c40)).BeginPath()
		for i := range 18 {
			if !tVis[i] {
				continue
			}
			u := float32(i) / 18
			u1, u2 := u+.014, u+.006
			s.pathPoly3(
				tU[i][0],
				s.project(x+lean*u1*u1-(.18-.099*u1), u1*height, z-.46*u1),
				s.project(x+lean*u2*u2+1.09*(.18-.099*u2), u2*height, z-.46*u2),
			)
		}
		s.Fill()
	}
	// Split leaflets follow a bowed rib. The lighter half of each frond faces the sun.
	// Pre-project clip-space basis vectors per frond, cull off-screen frond halves,
	// batch all halves by their 4 colors, and trace the smooth spine return with 2 QuadTo curves.
	baseX, baseZ := x+lean, z-.46
	m := &s.matrix
	c0x := m[0]*baseX + m[4]*height + m[8]*baseZ + m[12]
	c0y := m[1]*baseX + m[5]*height + m[9]*baseZ + m[13]
	c0w := m[3]*baseX + m[7]*height + m[11]*baseZ + m[15]
	halfW, halfH := s.w*.5, s.h*.5
	inv0 := 1 / max(.1, c0w)
	origin := xy{X: (1 + c0x*inv0) * halfW, Y: (1 - c0y*inv0) * halfH}

	type frondData struct {
		cux, cuy, cuw float32
		cwx, cwy, cww float32
		length        float32
		droop         float32
		wBase         float32
	}
	var fronds [12]frondData
	for i := range 12 {
		a := float32(i)*math.Pi/6 + .16
		sinA, cosA := palmFrondSin[i], palmFrondCos[i]
		length := height * palmFrondLen[i]
		droop := palmFrondDroop[i] + .17*sin(s.t*1.36+a)
		lenCosA, lenSinA := length*cosA, length*sinA
		fronds[i] = frondData{
			cux:    m[0]*lenCosA + m[8]*lenSinA,
			cuy:    m[1]*lenCosA + m[9]*lenSinA,
			cuw:    m[3]*lenCosA + m[11]*lenSinA,
			cwx:    -m[0]*sinA - .46*m[4] + m[8]*cosA,
			cwy:    -m[1]*sinA - .46*m[5] + m[9]*cosA,
			cww:    -m[3]*sinA - .46*m[7] + m[11]*cosA,
			length: length,
			droop:  droop,
			wBase:  length * .165,
		}
	}
	cyx, cyy, cyw := m[4], m[5], m[7]

	emitFrondHalf := func(fd *frondData, side float32) {
		wSide := fd.wBase * side
		wNotch := wSide * .42
		wSpine := wSide * -.025
		len44 := fd.length * .44
		lenDroop := fd.length * fd.droop
		var pPts, qPts [12]xy
		minX, maxX := origin.X, origin.X
		minY, maxY := origin.Y, origin.Y
		for j := 1; j <= 12; j++ {
			u := float32(j) / 12
			wp := wSide * palmLeafSinPi[j]
			risep := len44*palmLeafSin268[j] - lenDroop*u
			px := c0x + u*fd.cux + risep*cyx + wp*fd.cwx
			py := c0y + u*fd.cuy + risep*cyy + wp*fd.cwy
			pw := c0w + u*fd.cuw + risep*cyw + wp*fd.cww
			invp := 1 / max(.1, pw)
			p := xy{X: (1 + px*invp) * halfW, Y: (1 - py*invp) * halfH}

			un := u - .046
			wq := wNotch * palmNotchSinPi[j]
			riseq := len44*palmNotchSin268[j] - lenDroop*un
			qx := c0x + un*fd.cux + riseq*cyx + wq*fd.cwx
			qy := c0y + un*fd.cuy + riseq*cyy + wq*fd.cwy
			qw := c0w + un*fd.cuw + riseq*cyw + wq*fd.cww
			invq := 1 / max(.1, qw)
			q := xy{X: (1 + qx*invq) * halfW, Y: (1 - qy*invq) * halfH}

			pPts[j-1], qPts[j-1] = p, q
			minX = min(minX, p.X, q.X)
			maxX = max(maxX, p.X, q.X)
			minY = min(minY, p.Y, q.Y)
			maxY = max(maxY, p.Y, q.Y)
		}
		if maxX < 0 || minX > s.w || maxY < 0 || minY > s.h {
			return
		}
		s.MoveTo(origin.X, origin.Y)
		for k := range 12 {
			s.LineTo(pPts[k].X, pPts[k].Y).LineTo(qPts[k].X, qPts[k].Y)
		}
		spinePt := func(j int) xy {
			u := float32(j) / 12
			ws := wSpine * palmLeafSinPi[j]
			rises := len44*palmLeafSin268[j] - lenDroop*u
			px := c0x + u*fd.cux + rises*cyx + ws*fd.cwx
			py := c0y + u*fd.cuy + rises*cyy + ws*fd.cwy
			pw := c0w + u*fd.cuw + rises*cyw + ws*fd.cww
			inv := 1 / max(.1, pw)
			return xy{X: (1 + px*inv) * halfW, Y: (1 - py*inv) * halfH}
		}
		pTip := spinePt(12)
		p34 := spinePt(9)
		pMid := spinePt(6)
		p14 := spinePt(3)
		c1x, c1y := 2*p34.X-.5*(pTip.X+pMid.X), 2*p34.Y-.5*(pTip.Y+pMid.Y)
		c2x, c2y := 2*p14.X-.5*(pMid.X+origin.X), 2*p14.Y-.5*(pMid.Y+origin.Y)
		s.LineTo(pTip.X, pTip.Y).QuadTo(c1x, c1y, pMid.X, pMid.Y).QuadTo(c2x, c2y, origin.X, origin.Y).ClosePath()
	}

	colors := [4]core.Color{
		s.color(0x096659, 0x283755),
		s.color(0x24805f, 0x38435b),
		s.color(0x48a455, 0x4b565e),
		s.color(0x82bd53, 0x78655b),
	}
	// Batch dark frond halves (2 colors) then sunlit frond halves (2 colors).
	s.SetFillColor(colors[0]).BeginPath()
	for i := range 12 {
		if i%3 != 1 {
			emitFrondHalf(&fronds[i], -1)
		}
	}
	s.Fill()
	s.SetFillColor(colors[1]).BeginPath()
	for i := range 12 {
		if i%3 == 1 {
			emitFrondHalf(&fronds[i], -1)
		}
	}
	s.Fill()
	s.SetFillColor(colors[2]).BeginPath()
	for i := range 12 {
		if i%2 != 0 {
			emitFrondHalf(&fronds[i], 1)
		}
	}
	s.Fill()
	s.SetFillColor(colors[3]).BeginPath()
	for i := range 12 {
		if i%2 == 0 {
			emitFrondHalf(&fronds[i], 1)
		}
	}
	s.Fill()

	s.SetFillColor(s.color(0x674027, 0x3a2337)).BeginPath()
	rx, ry := .089*scale, .115*scale
	for i := range 3 {
		u := .964 + .028*sin(float32(i)*4)
		side := float32(i - 1) * 1.2
		p := s.project(x+lean*u*u+side*(.18-.099*u), u*height, z-.46*u)
		s.Ellipse(p.X, p.Y, rx, ry)
	}
	s.Fill()
}
