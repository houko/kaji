package studio

import (
	"image"
	"math"
	"strings"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// The islands replace the standard desk or counter inside the same collision envelope. Chairs keep their seat IDs and approach points.
func island(r roomLayout) bool {
	if !r.upper {
		return r.ID == "product" || r.ID == "design" || r.ID == "engineering"
	}
	switch r.ID {
	case "lobby", "product", "meeting", "lounge", "data", "support", "security":
		return true
	}
	return false
}

func equipRoom(scene *scenemodel.Built, r roomLayout) {
	if !island(r) {
		return
	}
	key := "room_" + r.ID
	for _, n := range scene.Models[key].Nodes {
		if strings.HasPrefix(n.Name, "decor.") && (r.ID == "meeting" || r.ID == "lobby" || r.ID == "lounge") {
			n.SetVisible(false)
		}
		if !strings.HasPrefix(n.Name, "part") || strings.Contains(n.Name, "_") {
			continue
		}
		p := n.Local.Pos
		if p.Y < .025 && len(n.Children()) == 0 {
			continue
		}
		switch r.Kind {
		case "desk":
			if absf(p.X) <= 1.31 && absf(p.Z+.30) < .52 {
				n.SetVisible(false)
			}
		case "lobby":
			if absf(p.Z+.18) < 1 && absf(p.X) < 2.15 {
				n.SetVisible(false)
			}
		case "lounge":
			if p.Z < 0 {
				n.SetVisible(false)
			}
		}
	}
	for id, n := range scene.Objects {
		if !strings.HasPrefix(id, "prop_"+r.ID+"_") {
			continue
		}
		p := n.Local.Pos
		if r.Kind == "meeting" && n.FindByName("round_table") != nil || r.Kind == "desk" && absf(p.Z+.3) < .55 || r.Kind == "lobby" && absf(p.Z+.18) < .6 {
			n.SetVisible(false)
		}
	}
}

type stationPanel struct {
	kind                   string
	x, y, z, width, height float32
}

// The face has its own UVs and hit target, while sharing the room's draw node.
func (p stationPanel) mount(scene *scenemodel.Built, b *fittings, art map[string]image.Image) {
	d := scene.Drawables[len(scene.Drawables)-1]
	b.box(0xffffff, p.x, p.y, p.z, p.width, p.height, .008)
	for _, v := range b.mesh.Positions {
		b.mesh.UVs = append(b.mesh.UVs, math3d.Vec2{X: .5 + (v.X-p.x)/p.width, Y: .5 - (v.Y-p.y)/p.height})
	}
	tex := workstationDisplay(p.kind, art)
	mat := scenemodel.Material{BaseColor: linearTint(0xffffff), BaseColorTexture: tex, Unlit: true}
	if tex.Image.Bounds().Dy() > 432 {
		mat.UVTransform.Scale = [2]float32{1, 1.0 / float32(len(displayPhases))}
	}
	d.Parts = append(d.Parts, scenemodel.Part{Mesh: b.mesh, MeshID: uint32(scene.Meshes), MaterialID: uint32(scene.Materials), VertexColors: b.colors, Material: mat})
	d.Node.SetLocalBounds(d.Node.LocalBounds.Union(b.mesh.Bounds()))
	scene.Materials++
	scene.Meshes++
	b.mesh, b.colors = render3d.Mesh{}, nil
}

func (b *fittings) stations(r roomLayout) []stationPanel {
	var panels []stationPanel
	panel := func(kind string, x, y, z, w, h float32) {
		b.trim(graphite, x, y, z-.045, w+.082, h+.082, .075)
		panels = append(panels, stationPanel{kind, x, y, z, w, h})
	}
	const navy = 0x17273c
	const blue = 0x3975b6
	const aqua = 0x55ddd7
	const amber = 0xffb347
	const scarlet = 0xf86256
	// Continuous inlay marks the production wings, with color by discipline.
	if r.upper {
		b.box(0x344456, 0, .016, 0, 2*r.Half[0]-.25, .002, 4.64)
		for _, s := range []float32{-1, 1} {
			b.box(departmentColor[r.ID], s*(r.Half[0]-.23), .02, 0, .075, .005, 4.52)
		}
	}
	if !island(r) {
		if r.upper {
			for _, s := range r.Seats {
				b.origin = vec{X: s.Pos[0], Z: s.Pos[1]}
				b.yaw = s.Yaw
				switch r.ID {
				case "design":
					b.trim(navy, 0, .763, .38, .69, .046, .38)
					b.box(0x9eb9cb, 0, .789, .38, .57, .009, .31)
					b.box(0x342942, .22, .798, .36, .011, .012, .26)
				case "marketing":
					b.cylinder(navy, .43, .80, .45, .19, .10)
					b.cylinder(ice, .43, .86, .45, .14, .026)
					for k := range 3 {
						b.place(&b.disc, amber, .43, .925, .45, .131, .012, .131, float32(k)*.9, 0, 0)
					}
				default:
					b.trim(navy, .44, .838, .48, .20, .22, .19)
					b.box(aqua, .44, .912, .38, .165, .012, .006)
					for j := range 5 {
						b.box(0x6584a5, .44, .86-float32(j)*.02, .382, .15, .008, .007)
					}
				}
			}
			b.origin, b.yaw = vec{}, 0
		}
		return nil
	}
	table := func(w, d float32) {
		for _, side := range []float32{-1, 1} {
			b.box(navy, side*w*.36, .36, -.3, .12, .71, d*.78)
			b.box(graphite, side*w*.36, .056, -.3, .18, .07, d*.86)
		}
		b.trim(timber, 0, .714, -.30, w, .09, d)
		b.box(0xffdea1, 0, .695, -.30+d/2, .93*w, .012, .008)
	}
	speaker := func(x, y, z float32) {
		b.trim(navy, x, y, z, .32, .55, .28)
		for i, d := range []float32{.215, .11} {
			yy := y - .085 + float32(i)*.233
			b.place(&b.disc, graphite, x, yy, z+.142, d, .027, d, math.Pi/2, 0, 0)
			b.place(&b.disc, amber, x, yy, z+.158, d*.54, .024, d*.54, math.Pi/2, 0, 0)
		}
	}
	if !r.upper {
		switch r.ID {
		case "design":
			for i, hero := range []string{"mira", "ken", "luna"} {
				x := float32(i-1) * .88
				b.trim(navy, x, .29, -.3, .82, .55, .62)
				b.box(brass, x, .535, -.3, .824, .035, .625)
				panel("print-"+hero, x, 1.385, -.21, .75, 1.52)
				b.box(0xffedcc, x, 2.19, -.27, .76, .024, .19)
			}
		case "engineering":
			table(2.58, 1.14)
			panel("wall3", 0, 1.48, -.23, 2, 1.12)
			for _, s := range []float32{-1, 1} {
				speaker(s*1.24, 1.04, -.27)
			}
		case "product":
			table(2.62, 1.22)
			b.box(navy, 0, .77, -.3, 2.4, .03, 1.08)
			for i := range 9 {
				x := float32(i-4) * .24
				h := .11 + .075*float32((i*7)%5)
				b.box(0x6182ac, x, .79+h/2, -.53, .20, h, .24)
				b.box(ice, x, .795+h, -.53, .217, .015, .26)
				for j := range 3 {
					b.box(amber, x, .83+.05*float32(j), -.405, .165, .012, .018)
				}
			}
			b.box(aqua, 0, .795, -.19, 2.38, .02, .28)
			for _, s := range []float32{-1, 1} {
				b.box(shell, .51*s, .88, -.17, .054, .16, .56)
			}
		}
		return panels
	}
	switch r.ID {
	case "lobby":
		// Project hub, with a low console and a continuous illuminated production wall.
		b.box(navy, 0, 1.47, -2.345, 6.48, 2.94, .145)
		for i := range 27 {
			x := float32(i-13) * .233
			b.box(0x365067, x, 1.51, -2.25, .05, 2.87, .066)
		}
		b.box(aqua, 0, 2.88, -2.19, 6.42, .023, .08)
		panel("product", 0, 1.72, -2.09, 3.48, 1.94)
		for _, s := range []float32{-1, 1} {
			panel("wall3", s*2.445, 1.72, -2.09, 1.16, .66)
			b.box(aqua, s*2.445, 1.25, -2.14, 1.13, .02, .045)
		}
		b.trim(navy, 0, .4, -.18, 3.15, .78, .74)
		b.trim(0x537892, 0, .835, -.18, 3.35, .1, .83)
		b.box(aqua, 0, .75, .195, 3.05, .026, .016)
		for j := range 6 {
			x := float32(j)*.5 - 1.25
			b.box(0x324866, x, .415, .197, .47, .50, .025)
			for k := range 5 {
				b.box(graphite, x, .55-.05*float32(k), .213, .35, .018, .01)
			}
		}
		for _, s := range []float32{-1, 1} {
			b.box(graphite, s*.8, 1, -.2, .1, .32, .12)
			panel("wall2", s*.8, 1.22, -.11, .87, .49)
		}
	case "meeting":
		// Diffusers, near-field monitors, suspended pop filters and a multichannel mixing desk.
		for i := range 27 {
			x := float32(i-13) * .3
			b.box(navy, x, 1.35, -2.33, .29, 1.96, .14)
			for j := range 3 {
				b.box(0x47516b, x, .72+.63*float32(j), -2.18, .26, .57, .10+.05*float32((i+j)%3))
			}
		}
		panel("audio", 0, 1.58, -1.98, 2.46, 1.22)
		for _, s := range []float32{-1, 1} {
			speaker(s*1.58, 1.55, -2)
		}
		b.cylinder(graphite, 0, .355, -.6, .68, .7)
		b.trim(navy, 0, .745, -.6, 1.66, .11, 1.31)
		for j := range 14 {
			x := float32(j)*.101 - .66
			b.box(0x647788, x, .805, -.30, .028, .01, .43)
			b.box(shell, x, .827, -.41+.059*float32(j%5), .067, .04, .05)
			for k, c := range []int{aqua, blue, scarlet} {
				b.box(c, x, .835, -.65-.10*float32(k), .054, .055, .05)
			}
		}
		for _, s := range []float32{-1, 1} {
			b.cylinder(graphite, s*.729, 1.098, -.78, .027, .60)
			b.box(graphite, s*.61, 1.39, -.78, .26, .022, .027)
			b.cylinder(0xabb2b8, s*.495, 1.25, -.78, .085, .27)
			b.place(&b.disc, navy, s*.495, 1.22, -.684, .157, .017, .157, math.Pi/2, 0, 0)
		}
	case "lounge":
		b.trim(navy, 0, .39, -2.145, 2.34, .77, .48)
		panel("play", 0, 1.58, -1.986, 2.48, 1.41)
		for _, s := range []float32{-1, 1} {
			speaker(s*.97, .43, -1.84)
		}
		b.trim(navy, 0, .229, -.6, .89, .45, .53)
		for _, s := range []float32{-1, 1} {
			x := s * .215
			b.trim(shell, x, .492, -.6, .30, .077, .145)
			for _, side := range []float32{-1, 1} {
				b.trim(graphite, x+side*.106, .49, -.54, .084, .077, .165)
				b.cylinder(blue, x+side*.087, .539, -.614, .046, .025)
			}
		}
	case "product":
		table(2.64, 1.28)
		b.box(0x1c4661, 0, .766, -.3, 2.51, .013, 1.18)
		for i := range 12 {
			x := .202*float32(i) - 1.11
			for j := range 5 {
				z := float32(j)*.207 - .72
				h := float32(1+(i+2*j)%3) * .049
				c := teal
				if (i/2)%4 == j {
					c = amber
					h = .046
				}
				b.box(c, x, .78+h/2, z, .188, h, .19)
			}
		}
		for _, s := range []float32{-1, 1} {
			b.cylinder(amber, s*1.105, .953, -.30, .065, .36)
		}
	case "data", "support", "security":
		table(2.62, 1.23)
		if r.ID == "data" {
			for _, s := range []float32{-1, 1} {
				x := s * 3.31
				b.box(navy, x, 1, -.3, .84, 2, .94)
				for i := range 12 {
					y := .185 + float32(i)*.15
					b.box(0x465f76, x, y, .18, .754, .125, .055)
					b.box(aqua, x-.29, y, .21, .079, .022, .014)
					for j := range 6 {
						b.box(graphite, x+.044*float32(j), y, .212, .018, .075, .015)
					}
				}
			}
			panel("data", 0, 1.38, -.184, 1.89, 1.06)
		} else if r.ID == "support" {
			for i := range 6 {
				x := float32(i)*.41 - 1.025
				b.box(graphite, x, 1, -.36, .051, .49, .14)
				panel([]string{"wall3", "wall4", "wall5"}[i%3], x, 1.136, -.22, .315, .48)
				b.box(ice, x, .775, .083, .182, .027, .082)
			}
		} else {
			for i := range 4 {
				x := float32(i)*.57 - .85
				b.box(0x2c4058, x, 1.25, -.28, .46, .98, .47)
				for j := range 8 {
					y := .87 + .105*float32(j)
					b.box(graphite, x, y, -.039, .41, .091, .022)
					b.box(aqua, x-.145, y, -.024, .052, .022, .01)
				}
			}
		}
	}
	return panels
}
