package studio

import "math"

const (
	graphite = 0x263445
	shell    = 0xeae6db
	brass    = 0xc69759
	timber   = 0xad7851
	teal     = 0x348c87
	ice      = 0x9adee8
)

var departmentColor = map[string]int{"product": 0xdba451, "design": 0xe88497, "engineering": 0x61a6e2, "launch": 0xe16451, "data": 0x9677c8, "marketing": 0xd370ad, "support": 0x42ae9b, "ops": 0x528484, "security": 0x89a6c2, "meeting": 0xdbc39f, "lounge": 0x69a697, "lobby": brass}

func (b *fittings) room(r roomLayout) {
	accent := departmentColor[r.ID]
	// Two inset lines break up the expanse of carpet without raising the walking surface.
	for _, s := range []float32{-1, 1} {
		b.box(shell, 0, .014, s*2.30, 2*r.Half[0]-.4, .002, .011)
		b.box(shell, s*(r.Half[0]-.2), .014, 0, .011, .002, 4.6)
	}
	if island(r) {
		return
	}
	switch r.Kind {
	case "desk":
		b.workshop(r, accent)
	case "meeting":
		b.meeting(r)
	case "lounge":
		b.lounge()
	case "lobby":
		b.reception()
	}
}

func (b *fittings) workshop(r roomLayout, accent int) {
	// Bench accessories follow the same local axes as the chairs. Leave a gap for each animated wrist.
	for i, s := range r.Seats[:r.furnished()] {
		b.yaw = s.Yaw
		b.origin = vec{X: s.Pos[0], Z: s.Pos[1] + cos(s.Yaw)*.65}
		b.trim(graphite, .407, .725, -.24, .202, .009, .25)
		b.trim(shell, .407, .745, -.263, .069, .039, .106)
		b.box(graphite, .407, .765, -.244, .006, .003, .036)
		for row := range 4 {
			for key := range 13 {
				if row == 0 && key >= 4 && key <= 8 {
					continue
				}
				color := 0x526278
				if key == 12 || row == 3 && key == 0 {
					color = accent
				}
				b.box(color, float32(key-6)*.03, .744, float32(row)*.024-.336, .026, .007, .020)
			}
		}
		b.box(0x647389, 0, .744, -.336, .143, .007, .02)
		b.trim(0x3a4755, -.48, .718, -.301, .148, .027, .052)
		b.box(ice, -.48, .733, -.3, .102, .002, .006)
		if r.ID != "support" {
			b.cylinder(0x432d25, .45, .821, -.05, .069, .003)
			for _, y := range []float32{.75, .797} {
				b.box(shell, .50, y, -.05, .041, .009, .012)
			}
			b.box(shell, .52, .773, -.05, .01, .053, .012)
		}
		// Different tools sit on the spare corner of each desk.
		if r.ID == "design" || r.ID == "marketing" || r.ID == "product" {
			b.box(accent, -.445, .728, -.096, .192, .016, .24)
			b.box(shell, -.445, .739, -.096, .179, .007, .225)
			b.box(graphite, -.397, .748, -.103, .011, .011, .171)
			b.box(brass, -.397, .748, -.038, .012, .012, .021)
		} else if r.ID != "support" {
			b.trim(graphite, -.48, .748, -.06, .16, .056, .118)
			for j := range 4 {
				b.box(ice, -.53+.025*float32(j), .75, -.121, .01, .006, .004)
			}
			for j := range 5 {
				b.box(0x65778a, -.52+.02*float32(j), .777, -.06, .006, .002, .06)
			}
		}
		b.box(accent, 0, .683, -.36, 1.18, .012, .012)
		for _, x := range []float32{-.54, .54} {
			b.box(graphite, x, .155, -.042, .04, .036, .43)
			b.box(0x8b99a8, x, .583, -.002, .055, .046, .5)
		}
		if i%2 == 0 {
			b.box(0x384957, .29, .58, -.05, .29, .052, .095)
		}
	}
	b.origin, b.yaw = vec{}, 0
	z := (r.Seats[0].Pos[1] + r.Seats[2].Pos[1]) / 2
	for i := range 5 {
		x := float32(i-2) * .5
		b.sprig(x, .86, z, .23, i)
	}
	for _, s := range []float32{-1, 1} {
		b.box(brass, 0, .855, z+s*.062, 2.60, .011, .008)
	}
	if !r.Closed {
		count := max(2, int(math.RoundToEven(float64(2*r.Half[0]/1.5))))
		for k := range count {
			x := (float32(2*k+1)/float32(count) - 1) * r.Half[0]
			for _, s := range []float32{-1, 1} {
				b.box(0x344456, x+.29*s, .45, -2.411, .568, .562, .017)
				b.box(brass, x+.065*s, .625, -2.389, .063, .014, .028)
			}
		}
		b.box(shell, 0, .952, -2.421, r.Half[0]*2, .022, .06)
	}
	// Shallow aluminum light rail and adjustable heads above the department display.
	b.box(graphite, 0, 2.314, -2.378, 2*r.Half[0]-.14, .047, .105)
	for _, s := range []float32{-1, 0, 1} {
		x := s * r.Half[0] * .65
		b.box(graphite, x, 2.316, -2.29, .046, .043, .21)
		b.trim(graphite, x, 2.275, -2.186, .34, .072, .125)
		b.box(0xffedbc, x, 2.238, -2.186, .302, .008, .098)
	}
	b.box(accent, 0, .073, -2.40, r.Half[0]*2-.12, .025, .04)
	if r.ID == "engineering" || r.ID == "product" || r.ID == "support" {
		x := float32(1.2)
		if r.ID == "engineering" {
			x = 1
		}
		for k := range 12 {
			a := float32(k) * math.Pi / 6
			b.place(&b.cube, graphite, x+.169*sin(a), 1.75+.169*cos(a), -2.361, .010, .027, .008, 0, 0, -a)
		}
	}
	if r.Closed {
		b.glass(r)
	}
}

func (b *fittings) sprig(x, y, z, size float32, index int) {
	for n := range 9 {
		t := float32(n)*2.4 + float32(index)
		a := .32 + float32(n%4)*.25
		height := size * (.42 + .065*float32(n%3))
		b.place(&b.leaf, []int{0x2c7165, 0x488955, 0x83ad65}[n%3], x+sin(t)*sin(a)*height, y+cos(a)*height, z+cos(t)*sin(a)*height, size*.32, height*2, size*.11, a, t, 0)
	}
}

func (b *fittings) glass(r roomLayout) {
	for _, s := range []float32{-1, 1} {
		for _, h := range []float32{.94, 1.0, 2.08} {
			b.box(0xabbfc8, s*r.Half[0], h, 0, .055, .018, 4.98)
		}
		for i := range 3 {
			x := s * r.Half[0]
			z := float32(i-1) * 1.66
			for _, h := range []float32{.19, 2.0} {
				b.box(graphite, x, h, z, .086, .088, .045)
			}
		}
	}
}

func (b *fittings) meeting(r roomLayout) {
	b.glass(r)
	b.cylinder(graphite, 0, .736, -.60, .34, .035)
	b.cylinder(0x647785, 0, .758, -.60, .28, .012)
	b.cylinder(ice, 0, .766, -.60, .095, .007)
	for i := range 5 {
		a := float32(i) * math.Pi * 2 / 5
		b.origin = vec{X: sin(a) * .72, Y: .722, Z: -.6 + cos(a)*.72}
		b.yaw = a
		b.trim(graphite, 0, .012, 0, .37, .022, .245)
		b.box(shell, 0, .025, 0, .344, .004, .217)
		for j := range 4 {
			b.box(0x929caa, -.04, .028, .03*float32(j)-.077, .178, .001, .004)
		}
		b.box(brass, .128, .034, 0, .013, .012, .176)
		b.cylinder(shell, .264, .055, -.06, .081, .11)
		b.cylinder(0x493127, .264, .111, -.06, .067, .003)
	}
	b.origin, b.yaw = vec{}, 0
	for _, s := range []float32{-1, 1} {
		for j := range 9 {
			b.box(timber, s*(r.Half[0]-.1-float32(j)*.114), 1.42, -2.372, .079, 1.76, .056)
		}
	}
	b.trim(graphite, 1.55, 1.034, -2.33, 1.03, .064, .09)
	b.place(&b.disc, ice, 1.55, 1.034, -2.28, .039, .022, .039, math.Pi/2, 0, 0)
	b.box(graphite, -1.2, .912, -2.332, 2.56, .035, .164)
	for k, c := range []int{graphite, teal, 0xae534e} {
		b.box(c, -1.98+.21*float32(k), .946, -2.303, .166, .022, .026)
	}
}

func (b *fittings) lounge() {
	for i := range 4 {
		x := -.9 + .6*float32(i)
		b.box(timber, x, .475, -1.91, .582, .864, .025)
		b.trim(brass, x, .835, -1.89, .205, .022, .041)
		for n := range 5 {
			b.box(0x85563e, x+.108*float32(n-2), .45, -1.896, .01, .72, .005)
		}
	}
	b.box(graphite, -.6, 1.028, -2.054, .42, .06, .21)
	b.box(0xa2acbb, -.60, 1.44, -2.08, .395, .07, .044)
	for _, x := range []float32{-.725, -.475} {
		b.place(&b.disc, brass, x, 1.36, -2.074, .058, .037, .058, math.Pi/2, 0, 0)
	}
	for i := range 3 {
		x := .2 + float32(i)*.25
		b.cylinder(shell, x, .997, -2.1, .157, .015)
		b.cylinder(0x674431, x, 1.111, -2.10, .082, .002)
	}
	b.cylinder(shell, .15, .428, -.55, .146, .012)
	b.cylinder(0x673f26, .15, .526, -.55, .067, .003)
	b.trim(teal, -.18, .444, -.56, .261, .036, .35)
	b.trim(shell, -.17, .475, -.61, .241, .026, .30)
	b.box(0xd59157, -.17, .489, -.63, .21, .003, .13)
	for _, s := range []float32{-1, 1} {
		b.place(&b.cushion, 0x619087, 1.43*s, .735, -.92, .196, .44, .49, .06, 0, -s*.20)
		b.place(&b.cushion, 0xe6b267, 1.41*s, .70, -.47, .18, .36, .39, .14, 0, -s*.27)
	}
}

func (b *fittings) reception() {
	for _, s := range []float32{-1, 1} {
		for j := range 5 {
			b.box(timber, s*(3.06+.054*float32(j)), 1.53, -2.224, .036, 2.88, .046)
		}
		b.box(brass, s*1.972, 1.57, -2.222, .026, 2.83, .042)
	}
	b.trim(graphite, .712, .919, .02, .063, .035, .21)
	b.cylinder(brass, .712, 1.012, .02, .014, .17)
	b.cylinder(graphite, .712, 1.10, .02, .015, .034)
}
