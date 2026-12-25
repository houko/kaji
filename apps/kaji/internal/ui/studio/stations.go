package studio

import (
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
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

// Keep the lobby light and rear wall, replacing only the authored reception props. A game studio shows two of its heroes on the pedestals; another company type shows its own props (atriumExhibits).
func installAtriumExhibits(doc *sceneformat.SceneDoc, company string) {
	for _, layer := range doc.Layers {
		for i := range layer.Objects {
			room := &layer.Objects[i]
			if room.ID != "room_lobby" {
				continue
			}
			kept := room.Children[:0]
			for _, child := range room.Children {
				if !strings.HasPrefix(child.ID, "prop_lobby_") {
					kept = append(kept, child)
				}
			}
			for _, name := range atriumExhibits(company) {
				model, scale := exhibitModel(name)
				kept = append(kept, sceneformat.ObjectDoc{ID: "prop_lobby_" + name, Model: model, ScaleX: &scale, ScaleY: &scale, ScaleZ: &scale})
			}
			room.Children = kept
			return
		}
	}
}

func indexRoomProps(scene *scenemodel.Built) map[string][]*scene3d.Node {
	byRoom := make(map[string][]*scene3d.Node, 16)
	for id, n := range scene.Objects {
		rest, ok := strings.CutPrefix(id, "prop_")
		if !ok {
			continue
		}
		if i := strings.LastIndexByte(rest, '_'); i > 0 {
			room := rest[:i]
			byRoom[room] = append(byRoom[room], n)
		}
	}
	return byRoom
}

func equipRoom(scene *scenemodel.Built, r roomLayout, company string) {
	equipRoomWith(scene, r, company, nil)
}

func equipRoomWith(scene *scenemodel.Built, r roomLayout, company string, props []*scene3d.Node) {
	if !island(r) {
		return
	}
	if r.ID == "lobby" {
		poses := crowd{rigs: make(map[*scene3d.Node]*rig)}
		for i, name := range atriumExhibits(company) {
			root := scene.Objects["prop_lobby_"+name]
			if root == nil {
				continue
			}
			side := float32(2*i - 1)
			if !gameKind(company) {
				// A rigid prop stands on the pedestal, turned towards the middle of the lobby like the figures.
				root.SetPosition(vec{X: 2.58 * side, Y: .55, Z: .52})
				root.SetRotation(math3d.QuatFromEuler(0, -side*.46, 0))
				continue
			}
			pose := upright(0, 0, 0, 0)
			pose.pos = vec{X: 2.58 * side, Y: .55, Z: .52}
			pose.yaw = -side * .46
			pose.joints[jCuffR][0] = -.65
			pose.joints[jArmL][2] = -.24
			poses.rig(root).apply(pose)
		}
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
	checkProp := func(n *scene3d.Node) {
		p := n.Local.Pos
		if r.Kind == "meeting" && n.FindByName("round_table") != nil || r.Kind == "desk" && absf(p.Z+.3) < .55 {
			n.SetVisible(false)
		}
	}
	if props != nil {
		for _, n := range props {
			checkProp(n)
		}
		return
	}
	prefix := "prop_" + r.ID + "_"
	for id, n := range scene.Objects {
		if strings.HasPrefix(id, prefix) {
			checkProp(n)
		}
	}
}

// vacateSeats hides the furniture of the seats the company does not staff (roomLayout.furnished): each one's chair and, at a bench, its desk and monitors. A shared island stays whole.
func vacateSeats(scene *scenemodel.Built, r roomLayout) {
	vacateSeatsWith(scene, r, nil)
}

func vacateSeatsWith(scene *scenemodel.Built, r roomLayout, props []*scene3d.Node) {
	vacant := r.Seats[r.furnished():]
	if len(vacant) == 0 {
		return
	}
	roomNodes := scene.Models["room_"+r.ID].Nodes
	if props == nil {
		prefix := "prop_" + r.ID + "_"
		for id, n := range scene.Objects {
			if strings.HasPrefix(id, prefix) {
				props = append(props, n)
			}
		}
	}
	for _, s := range vacant {
		desk := s.desk()
		// The bench desk is a group at the top of the room model, as kaji-assets/studio/models/build.py desk_station places it.
		for _, n := range roomNodes {
			p := n.Local.Pos
			if strings.HasPrefix(n.Name, "part") && !strings.Contains(n.Name, "_") && len(n.Children()) > 0 && absf(p.X-desk[0]) < .02 && absf(p.Z-desk[1]) < .02 {
				n.SetVisible(false)
			}
		}
		for _, n := range props {
			p := n.Local.Pos
			chair := n.FindByName("chair") != nil && absf(p.X-s.Pos[0]) < .02 && absf(p.Z-s.Pos[1]) < .02
			screen := slices.ContainsFunc(n.Children(), func(c *scene3d.Node) bool { return strings.HasPrefix(c.Name, "monitor") }) && absf(p.X-desk[0]) < .45 && absf(p.Z-desk[1]) < .35
			if chair || screen {
				n.SetVisible(false)
			}
		}
	}
}

type stationPanel struct {
	kind                   string
	x, y, z, width, height float32
}

// The face has its own UVs and hit target, while sharing the room's draw node.
func (p stationPanel) mount(scene *scenemodel.Built, b *fittings, display func(string) *scenemodel.Texture) {
	d := scene.Drawables[len(scene.Drawables)-1]
	b.box(0xffffff, p.x, p.y, p.z, p.width, p.height, .008)
	for _, v := range b.mesh.Positions {
		b.mesh.UVs = append(b.mesh.UVs, math3d.Vec2{X: .5 + (v.X-p.x)/p.width, Y: .5 - (v.Y-p.y)/p.height})
	}
	tex := display(p.kind)
	mat := scenemodel.Material{BaseColor: linearTint(0xffffff), BaseColorTexture: tex, Unlit: true}
	if !strings.HasPrefix(tex.Name, "studio-print-") {
		setDisplayFrame(&mat, 0, 0)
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
		floor := 0x344456
		switch r.ID {
		case "design", "marketing":
			floor = 0x73555b
		case "product":
			floor = 0x516575
		case "data", "security", "support", "ops":
			floor = 0x245353
		}
		switch r.level {
		case 2:
			floor = 0x284052
		case 3:
			floor = 0x886652
		case 4:
			floor = 0x374571
		}
		b.box(floor, 0, .016, 0, 2*r.Half[0]-.25, .002, 4.64)
		if r.Kind == "desk" || r.ID == "meeting" {
			x := -r.Half[0] + 1.18
			panel("review", x, 2.64, -2.04, 1.66, .93)
			b.box(graphite, x, 2.37, -2.26, .16, .58, .24)
			b.box(departmentColor[r.ID], x, 2.129, -2.04, 1.7, .027, .02)
		}
		for _, s := range []float32{-1, 1} {
			b.box(departmentColor[r.ID], s*(r.Half[0]-.23), .02, 0, .075, .005, 4.52)
		}
	}
	if !island(r) {
		if r.level == 0 && r.ID == "meeting" {
			panel("milestones", 0, 1.82, -2.10, 2.82, 1.53)
			for _, side := range []float32{-1, 1} {
				for i := range 6 {
					b.box(brass, side*(1.65+.18*float32(i)), 1.63, -2.16, .032, 2.32, .05)
				}
			}
		}
		if r.ID == "lobby" {
			panel("lobby", 0, .97, -2.17, 3.54, .99)
			return panels
		}
		if r.upper {
			for _, s := range r.Seats[:min(r.Stations, r.furnished())] {
				b.origin = vec{X: s.Pos[0], Z: s.Pos[1]}
				b.yaw = s.Yaw
				switch {
				case r.level == 3 && (r.ID == "design" || r.ID == "engineering") || r.level == 1 && r.ID == "design":
					b.trim(navy, 0, .763, .38, .69, .046, .38)
					b.box(0x9eb9cb, 0, .789, .38, .57, .009, .31)
					b.box(0x342942, .22, .798, .36, .011, .012, .26)
				case r.level == 3 && r.ID == "marketing":
					b.cylinder(navy, .43, .80, .45, .19, .10)
					b.cylinder(ice, .43, .86, .45, .14, .026)
					for k := range 3 {
						b.place(&b.disc, amber, .43, .925, .45, .131, .012, .131, float32(k)*.9, 0, 0)
					}
				case r.level == 1:
					for j := range 3 {
						b.box([]int{shell, amber, ice}[j], .4+.035*float32(j), .76+.018*float32(j), .38, .29, .017, .32)
					}
				case r.level == 4:
					b.trim(graphite, .43, .94, .43, .29, .42, .026)
					b.box(ice, .43, .95, .41, .245, .35, .01)
					for j := range 4 {
						b.box(teal, .42, .85+float32(j)*.06, .4, .17, .018, .006)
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
		return panels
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
			panel("play", 0, 1.48, -.23, 2, 1.12)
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
		// One continuous video wall, flanked by two illuminated figure cases.
		b.box(navy, 0, 1.5, -2.345, 6.52, 3, .15)
		for i := range 37 {
			b.box(0x365067, float32(i-18)*.175, 1.5, -2.24, .048, 2.92, .08)
		}
		for _, y := range []float32{.27, 2.79} {
			b.box(aqua, 0, y, -2.19, 6.42, .022, .06)
		}
		switch r.level {
		case 2:
			panel("engineering", -.98, 1.54, -2.09, 3.32, 1.91)
			panel("data", 1.71, 1.54, -2.09, 1.88, 1.91)
		case 3:
			for i, hero := range []string{"mira", "ken", "luna"} {
				panel("print-"+hero, float32(i-1)*1.65, 1.55, -2.09, 1.34, 2.18)
			}
		case 4:
			panel("data", -.98, 1.54, -2.09, 3.32, 1.91)
			panel("launch", 1.71, 1.54, -2.09, 1.88, 1.91)
		default:
			panel("milestones", -.98, 1.54, -2.09, 3.32, 1.91)
			panel("build", 1.71, 1.54, -2.09, 1.88, 1.91)
		}
		for _, side := range []float32{-1, 1} {
			x := side * 2.58
			b.trim(navy, x, .275, .52, 1.14, .51, 1.14)
			b.trim(0x768c99, x, .47, .52, 1.16, .08, 1.16)
			b.cylinder(aqua, x, .52, .52, 1, .025)
			b.cylinder(0x425873, x, .54, .52, .93, .02)
			b.box(aqua, x, .395, 1.096, 1.04, .018, .012)
			for _, edge := range []float32{-1, 1} {
				b.trim(0x486178, x+edge*.51, .87, .02, .08, .82, .095)
				b.box(aqua, x+edge*.51, .87, .072, .018, .78, .01)
			}
			b.box(0x142234, x, .87, -.015, 1, .82, .055)
			b.trim(0xe1b878, x, .24, 1.096, .36, .12, .012)
		}
	case "meeting":
		if r.level != 3 {
			panel(map[int]string{1: "milestones", 2: "build", 4: "launch"}[r.level], 0, 1.51, -2.04, 3.34, 1.8)
			b.cylinder(navy, 0, .36, -.6, .7, .7)
			b.trim(timber, 0, .74, -.6, 1.82, .11, 1.27)
			for _, side := range []float32{-1, 1} {
				b.trim(graphite, side*.47, .806, -.54, .54, .026, .36)
				b.trim(0x7097b4, side*.47, .822, -.54, .48, .01, .30)
				speaker(side*1.96, 1.47, -2.03)
			}
			break
		}
		// Diffusers, near-field monitors, suspended pop filters and a multichannel mixing desk.
		for i := range 21 {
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
		if r.level == 3 {
			panel("lineup", 0, 1.63, -1.986, 4.12, 2.12)
		} else if r.level == 2 {
			for _, x := range []float32{-1, 1} {
				panel("play", x, 1.53, -1.986, 1.87, 1.14)
			}
		} else {
			panel("play", 0, 1.58, -1.986, 2.48, 1.41)
		}
		for _, s := range []float32{-1, 1} {
			speaker(s*.97, .43, -1.84)
		}
		b.trim(navy, 0, .229, -.6, .89, .45, .53)
		if !gameKind(b.company) {
			b.coffeeTable()
			break
		}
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
		switch r.level {
		case 2:
			for i, kind := range []string{"engineering", "build"} {
				x := float32(i)*1.24 - .62
				b.trim(navy, x, .79, -.45, .51, .055, .31)
				b.trim(graphite, x, 1.1, -.52, .082, .62, .08)
				panel(kind, x, 1.31, -.445, 1.13, .676)
				b.trim(0x172334, x, .779, -.02, .94, .041, .274)
				for j := range 4 {
					for k := range 13 {
						b.box(0x60758b, x-.424+float32(k)*.07, .804, -.117+float32(j)*.06, .052, .015, .041)
					}
				}
			}
			return panels
		case 3:
			for i, hero := range []string{"mira", "ken", "luna"} {
				x := float32(i-1) * .84
				b.trim(brass, x, 1.296, -.58, .046, 1.06, .06)
				b.trim(timber, x, .81, -.53, .75, .076, .31)
				panel("print-"+hero, x, 1.35, -.439, .65, .94)
				b.trim(shell, x, .772, -.04, .54, .018, .32)
				for k, color := range []int{scarlet, amber, blue, teal} {
					b.box(color, x-.18+float32(k)*.12, .787, -.104, .096, .013, .115)
				}
				b.trim(graphite, x, .793, .045, .43, .021, .026)
			}
			return panels
		case 4:
			for i := range 4 {
				x := float32(i)*.602 - .903
				b.trim(graphite, x, .798, -.36, .45, .075, .41)
				b.trim(navy, x, 1.075, -.41, .154, .54, .12)
				panel("device", x, 1.234, -.294, .388, .727)
				b.box([]int{aqua, aqua, amber, aqua}[i], x, .8, -.144, .24, .014, .01)
			}
			return panels
		}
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
		if r.ID == "data" && (r.level == 1 || r.level == 4) {
			for i, kind := range []string{"data", "review"} {
				x := float32(i)*1.22 - .61
				b.trim(graphite, x, 1, -.4, .08, .5, .09)
				panel(kind, x, 1.3, -.32, 1.1, .69)
				b.trim(ice, x, .78, .05, .79, .03, .22)
			}
		} else if r.ID == "data" {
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
		} else if r.ID == "security" && r.level == 3 {
			speaker(-.96, 1.1, -.32)
			speaker(.96, 1.1, -.32)
			panel("audio", 0, 1.21, -.32, 1.22, .7)
			for k := range 12 {
				b.box(ice, float32(k)*.09-.51, .8, .08, .076, .04, .25)
			}
		} else if r.ID == "support" && r.level < 4 || r.ID == "security" && r.level != 2 {
			kind := "review"
			if r.level == 3 {
				kind = "design"
			} else if r.level == 2 {
				kind = "engineering"
			} else if r.level == 4 {
				kind = "launch"
			}
			b.trim(graphite, 0, 1, -.42, .12, .5, .08)
			panel(kind, 0, 1.35, -.33, 1.82, 1)
			for i := range 2 {
				x := float32(i)*1.22 - .61
				b.trim(navy, x, .777, .05, .76, .044, .34)
				b.box(ice, x, .802, .05, .7, .01, .29)
			}
		} else if r.ID == "support" {
			for i := range 6 {
				x := float32(i)*.41 - 1.025
				b.box(graphite, x, 1, -.36, .051, .49, .14)
				panel("device", x, 1.136, -.22, .315, .48)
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

// The vocal booth has a clear side window to the engineer and a telescoping entrance.
func (b *fittings) vocalBooth() {
	const felt = 0x394358
	b.box(0x232e41, 3.44, .04, -1, 1.68, .035, 2.44)
	for _, x := range []float32{2.54, 4.21} {
		for _, z := range []float32{-2.19, .26} {
			b.trim(graphite, x, 1.36, z, .12, 2.72, .12)
		}
		for _, y := range []float32{.47, 2.42} {
			b.box(felt, x, y, -.97, .12, .86, 2.44)
		}
		for _, y := range []float32{.93, 2.14, 2.78} {
			b.box(timber, x, y, -.97, .145, .064, 2.54)
		}
	}
	b.box(felt, 4.21, 1.52, -.97, .12, 1.3, 2.38)
	for i := range 12 {
		x := 2.61 + .14*float32(i)
		b.box(felt, x, 1.4, -2.27, .13, 2.72, .125)
		b.box(timber, x, 1.41, -2.19, .044, 2.49, .045)
		b.box(0x526178, 4.12, 1.5, -2+.18*float32(i), .07, 2.27, .14)
	}
	b.box(graphite, 3.97, 1.34, .28, .64, 2.65, .12)
	b.box(graphite, 3.36, 2.62, .28, 1.76, .28, .19)
	b.box(ice, 3.36, 2.57, .38, .85, .034, .02)
	b.box(0xf7c880, 3.38, 2.72, -2.06, 1.57, .035, .09)
	// Floor stand, shock mount, capsule, pop filter and cable.
	b.cylinder(graphite, 3.54, .075, -1.34, .4, .052)
	b.cylinder(brass, 3.54, .81, -1.34, .028, 1.46)
	b.trim(graphite, 3.46, 1.54, -1.34, .24, .04, .04)
	b.cylinder(0xced2d3, 3.35, 1.55, -1.34, .097, .245)
	b.cylinder(graphite, 3.35, 1.5, -1.34, .14, .038)
	b.place(&b.disc, graphite, 3.35, 1.56, -1.19, .165, .015, .165, math.Pi/2, 0, 0)
	b.cylinder(graphite, 3.5, .8, -1.34, .012, 1.44)
}

func (b *fittings) boothDoor(i int) {
	x, z := 2.86+.52*float32(i), .36+.055*float32(i)
	b.box(0x29384a, x, 1.26, z, .515, 2.42, .045)
	for _, y := range []float32{.52, 1.26, 2} {
		b.trim(0x506075, x, y, z+.024, .46, .68, .018)
	}
	b.box(brass, x-.21, 1.26, z+.036, .018, 2.26, .01)
}
