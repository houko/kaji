package studio

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func (b *fittings) atrium() {
	// Executive workstation, tray and fluted pedestal faces.
	for _, x := range []float32{-3.826, -1.774} {
		for j := range 7 {
			b.box(timber, x+.054*float32(j-3), .44, -.557, .036, .63, .023)
		}
		b.box(brass, x, .119, -.555, .405, .018, .026)
	}
	b.trim(graphite, -2.8, .832, -1.208, .58, .01, .168)
	for j := range 14 {
		b.box(0x71859a, -3+.03*float32(j), .842, -1.206, .024, .007, .106)
	}
	b.trim(shell, -2.43, .844, -1.185, .072, .038, .11)
	for j := range 5 {
		b.box(brass, -3.46+.33*float32(j), .469, -.571, .01, .482, .01)
	}
	// Terrace caps, deck fasteners and glass clamps stay outside the walkable rectangle.
	t := layout.Terrace
	for _, x := range []float32{t.Min[0] + .05, t.Max[0] - .05} {
		for i := range 18 {
			z := t.Min[1] + (float32(i)+.5)*(t.Max[1]-t.Min[1])/18
			b.cylinder(graphite, x+.14*float32(math.Copysign(1, float64(8.9-x))), .001, z, .022, .002)
			if i%3 == 1 {
				b.box(0x889caa, x, .163, z, .10, .11, .093)
			}
		}
	}
	for i := range 13 {
		x := t.Min[0] + (float32(i)+.5)*(t.Max[0]-t.Min[0])/13
		b.box(0x526272, x, .16, t.Max[1]-.05, .106, .12, .112)
		b.box(brass, x, .21, t.Max[1]-.05, .112, .014, .12)
	}
	// Inset profiles on the four corner posts.
	for _, sx := range []float32{-1, 1} {
		for _, sz := range []float32{-1, 1} {
			x, z := sx*(layout.Bounds.Max[0]+.1), sz*(layout.Bounds.Max[1]+.1)
			for i := range 5 {
				shift := float32(i-2) * .08
				b.box(timber, x+shift, 1.8, z-sz*.23, .048, 3.4, .028)
				b.box(timber, x-sx*.23, 1.8, z+shift, .028, 3.4, .048)
			}
		}
	}
}

func (b *fittings) canopy(layout *officeLayout) {
	// Recessed ventilation slots alternate with the existing light grid. All fittings inherit the ceiling's cutaway.
	for x := -22; x <= 22; x += 4 {
		for z := -15; z <= 15; z += 6 {
			b.box(0xb5bfca, float32(x), 3.565, float32(z), 1.39, .037, .29)
			for i := range 4 {
				b.box(0x4e6074, float32(x), 3.544, float32(z)+.057*float32(i)-.085, 1.26, .014, .026)
			}
		}
	}
	for _, r := range layout.Rooms {
		b.origin = vec{X: r.Center[0], Z: r.Center[1]}
		for _, s := range []float32{-1, 1} {
			b.box(0x6c7683, 0, 3.516, 2.13*s, 2*r.Half[0]-.3, .093, .15)
			b.box(0xffe7bc, 0, 3.467, 2.13*s, 2*r.Half[0]-.46, .012, .078)
		}
		b.cylinder(shell, 0, 3.548, 0, .32, .08)
		b.cylinder(0xb0b7c3, 0, 3.504, 0, .23, .025)
	}
}

// Place each side in its own culling volume. All heights use the office floor as zero.
func (b *fittings) district(side int) {
	edge := layout.Bounds.Max[1] + .3
	if side%2 == 1 {
		edge = layout.Bounds.Max[0] + .3
	}
	b.yaw = float32(side) * math.Pi / 2
	b.origin = frame{yaw: b.yaw}.turn(vec{Z: edge})
	rail, track := float32(-5.2), float32(2.6)
	if side == 0 {
		track = 3.33
	}
	if side%2 == 1 {
		rail = -5.8
	}
	for _, s := range []float32{-1, 1} {
		b.box(0x667585, 0, rail+.11, track+s*.86, 105, .12, .054)
		for i := -5; i <= 5; i++ {
			b.box(0x99a4ac, float32(i)*9, rail-.23, track+s*.41, 1.48, .46, .73)
		}
	}
	for j := range 104 {
		b.box(0x647385, float32(j)-51.5, rail+.36, track, .12, .034, 1.18)
	}
	// A sheltered quay and three staggered gantries across the channel.
	for i := -4; i <= 4; i++ {
		x := float32(i) * 8
		b.box(0x69798c, x, -11.61, 27, 7.99, .81, 2.2)
		b.box(0xbac5ca, x, -11.15, 25.96, 7.99, .16, .082)
		for j := range 4 {
			b.box(graphite, x+2*float32(j)-3, -11.04, 26.2, .18, .25, .18)
		}
		if (i+side)%3 != 0 {
			continue
		}
		for _, s := range []float32{-1, 1} {
			b.box(0xdeb079, x+s*2.15, -8.7, 27, .31, 5.1, .36)
			b.place(&b.cube, 0xbf724b, x+s*1.4, -7.3, 27, .19, 2.92, .24, 0, 0, -s*.53)
		}
		b.box(0xe5b579, x, -6.13, 27, 7.4, .43, .56)
		b.box(graphite, x, -6.51, 27, 1.1, .35, .64)
	}
	// Distinct profiles beyond the rail. A ribbed glass drum, service penthouse and roof fins break up the rectilinear office district.
	for n := -2; n <= 2; n++ {
		x := float32(n)*17 + float32(side)*1.6
		z := float32(53)
		top := float32(4 + (n*n+side*5)%9)
		width := float32(4.8)
		if (n+side)%2 == 0 {
			b.cylinder(0x65879e, x, (top-12)/2, z, width, 12+top)
			for k := range 10 {
				b.cylinder(0xaec4cd, x, top-float32(k)*1.42, z, width+.16, .13)
			}
			b.cylinder(0x93acbc, x, top+.48, z, width*.78, .92)
			for k := range 12 {
				angle := math.Pi * float32(k) / 6
				b.box(0xbac9ce, x+sin(angle)*2.44, (top-12)/2, z+cos(angle)*2.44, .104, top+12, .104)
			}
		} else {
			b.box(0x8297ae, x, (top-12)/2, z, width, 12+top, 4.5)
			b.box(0x507490, x, (top-12)/2, z-2.27, width-.28, top+11.8, .086)
			for j := range 9 {
				b.box(0xb2c7d7, x+.54*float32(j-4), (top-12)/2, z-2.38, .083, top+12.5, .18)
			}
			for j := range 8 {
				b.box(0x9eb2be, x, top-float32(j)*1.64, z-2.36, width, .095, .18)
			}
			b.box(0xb1c5cf, x, top+.81, z, 3.48, 1.62, 3.2)
			b.box(0x6c8096, x, top+2.7, z, .14, 2.4, .14)
		}
	}
}

// Use the packed roof slabs as anchors so the equipment follows the randomized skyline in kaji-assets/studio/models/build.py.
func (b *fittings) rooftops(scene *scenemodel.Built) {
	officeParts(scene, func(d *scenemodel.Drawable, i int, material string) {
		if d.Object != "office_floor" || i != 0 || d.Node.Local.Pos.Y >= 0 {
			return
		}
		b.origin = d.Node.Local.Pos
		size := d.Node.Local.Scale
		w, l := size.X, size.Z
		switch {
		case material == "mist" && absf(size.Y-.18) < .001 && min(w, l) > 4:
			// A narrow service chase with roof-edge beacons and shaded side returns.
			for _, s := range []float32{-1, 1} {
				b.box(0x557088, s*(w*.5-.14), .37, 0, .12, .09, l-.24)
				b.box(0xffcb87, s*(w*.5-.14), .47, -l*.5+.18, .13, .13, .13)
				for j := range 3 {
					b.box(0x879dae, s*(w*.5+.02), -1.28-float32(j)*1.46, 0, .29, .09, l-.09)
				}
			}
		case material == "window" && absf(size.Y-.23) < .001 && max(w, l) > 2:
			// Photovoltaic panels have aluminium rails and a split down the cell bank.
			b.yaw = 0
			if w > l {
				b.yaw = math.Pi / 2
				w, l = l, w
			}
			for _, x := range []float32{-.49, 0, .49} {
				b.box(0x94b4c4, x*w, .128, 0, .034, .035, l)
			}
			for k := -3; k <= 3; k++ {
				b.box(0x7394ac, 0, .121, l*float32(k)/7, w, .014, .023)
			}
			b.yaw = 0
		case material == "roof" && absf(size.Y-.25) < .001 && min(w, l) > 4:
			for j := range 24 {
				a := float32(j) * math.Pi / 12
				b.box(0xacc5cc, .486*w*sin(a), -2.15, .486*l*cos(a), .077, 4.27, .077)
				if j%3 == 0 {
					b.box(0xffc478, .454*w*sin(a), .655, .454*l*cos(a), .105, .102, .105)
				}
			}
		case material == "harbor" && absf(size.Y-.06) < .001 && w > 1 && absf(w-l) < .01:
			for _, x := range []float32{-.17, .17} {
				b.box(shell, x*w, .042, 0, .068*w, .02, .54*w)
			}
			b.box(shell, 0, .042, 0, .29*w, .02, .068*w)
		}
	})
}

// The parapet wraps the slab on the glazing line, independently of the interior cutaway.
const eaveDepth = 3.12

func (b *fittings) eave(side int, l *officeLayout) {
	edge := l.Bounds.Max[1-side%2] + .3
	span := l.Bounds.Max[side%2] + .3
	if side%2 == 1 {
		span -= eaveDepth
	}
	b.yaw = float32(side) * math.Pi / 2
	b.origin = frame{yaw: b.yaw}.turn(vec{Y: ceilingY, Z: edge})
	b.box(0x263c55, 0, .046, -1.40, span*2, .144, 3.44)
	b.box(0xc2ccd2, 0, .16, -1.40, span*2, .10, 3.42)
	b.box(0xd5b170, 0, .092, .323, span*2, .048, .024)
	b.box(0x5f7584, 0, .31, .14, span*2, .20, .19)
	b.box(0xe1ded3, 0, .433, .14, span*2, .046, .28)
	b.box(0x8196a4, 0, .237, -3.06, span*2, .055, .12)
	for x := -span + 2; x < span; x += 2 {
		b.box(0xffedca, x, -.035, -2.84, 1.86, .022, .08)
		b.box(0x8595a0, x, .214, -1.48, .019, .012, 2.94)
	}
	b.origin, b.yaw = vec{}, 0
}

// Rooftop equipment stays above the solid slab, out of the room lighting pass.
func (b *fittings) roofDeck() {
	b.origin = vec{Y: ceilingY + .1}
	b.box(0xafbbc0, 0, .016, 0, 55.2, .032, 34.6)
	for i := -8; i <= 8; i++ {
		b.box(0x96a5ad, float32(i)*3, .035, 0, .045, .009, 34.6)
	}
	for i := -5; i <= 5; i++ {
		b.box(0x96a5ad, 0, .035, float32(i)*3, 55.2, .009, .045)
	}
	for _, s := range []float32{-1, 1} {
		// Raised northlight strips with metal mullions.
		for _, z := range []float32{-9, 9} {
			b.box(0x43546a, 13*s, .29, z, 19, .52, 5.4)
			b.box(0x245476, 13*s, .57, z, 18.8, .06, 5.24)
			for j := -6; j <= 6; j++ {
				b.box(0xacc1ce, 13*s+1.55*float32(j), .63, z, .07, .07, 5.3)
			}
			for j := -2; j <= 2; j++ {
				b.box(0xadc7d1, 13*s, .64, z+1.3*float32(j), 18.7, .06, .06)
			}
		}
		// Paired heat exchangers and protected service ducts.
		b.box(0x748693, 17*s, .25, 0, 12, .42, 1.4)
		for j := range 3 {
			x := s * (13 + float32(j)*4.5)
			b.trim(shell, x, .77, 0, 3.55, 1.48, 4.6)
			for _, z := range []float32{-1.04, 1.04} {
				b.cylinder(graphite, x, 1.53, z, 1.9, .09)
				for k := range 5 {
					b.place(&b.disc, 0x627581, x, 1.59, z, 1.7, .036, .16, 0, float32(k)*math.Pi/5, 0)
				}
				b.cylinder(0xb8c7cc, x, 1.64, z, .47, .12)
			}
		}
	}
	b.cylinder(0x253950, 0, .06, 0, 13, .06)
	b.cylinder(brass, 0, .103, 0, 12.48, .03)
	b.cylinder(0x364f61, 0, .13, 0, 12.1, .03)
	for _, s := range []float32{-1, 1} {
		b.box(shell, s*1.7, .16, 0, .68, .03, 5.5)
	}
	b.box(shell, 0, .16, 0, 2.72, .03, .7)
	b.origin = vec{}
}
