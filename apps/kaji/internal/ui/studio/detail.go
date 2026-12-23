package studio

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// Static fittings share a single indexed mesh per room, inheriting its visibility and lighting.
type fittings struct {
	mesh                             render3d.Mesh
	colors                           []math3d.Vec4
	origin                           vec
	yaw                              float32
	cube, round, disc, leaf, cushion render3d.Mesh
	// company is the company type the storey is furnished for (companyLook).
	company string
}

func linearTint(rgb int) math3d.Vec4 {
	channel := func(n int) float32 { return float32(math.Pow(float64((rgb>>n)&255)/255, 2.2)) }
	return math3d.Vec4{X: channel(16), Y: channel(8), Z: channel(0), W: 1}
}

func (b *fittings) place(shape *render3d.Mesh, tint int, x, y, z, w, h, d, pitch, yaw, roll float32) {
	center := b.origin.Add(frame{yaw: b.yaw}.turn(vec{X: x, Y: y, Z: z}))
	q := math3d.QuatFromEuler(pitch, yaw+b.yaw, roll)
	base := uint32(len(b.mesh.Positions))
	color := linearTint(tint)
	for i, v := range shape.Positions {
		n := shape.Normals[i]
		point := q.RotateVec3(vec{X: v.X * w, Y: v.Y * h, Z: v.Z * d})
		normal := q.RotateVec3(vec{X: n.X / w, Y: n.Y / h, Z: n.Z / d}.Norm())
		b.mesh.Positions = append(b.mesh.Positions, center.Add(point))
		b.mesh.Normals = append(b.mesh.Normals, normal)
		b.colors = append(b.colors, color)
	}
	for _, j := range shape.Indices {
		b.mesh.Indices = append(b.mesh.Indices, base+j)
	}
}

func (b *fittings) box(c int, x, y, z, w, h, d float32) {
	b.place(&b.cube, c, x, y, z, w, h, d, 0, 0, 0)
}
func (b *fittings) trim(c int, x, y, z, w, h, d float32) {
	b.place(&b.round, c, x, y, z, w, h, d, 0, 0, 0)
}
func (b *fittings) cylinder(c int, x, y, z, w, h float32) {
	b.place(&b.disc, c, x, y, z, w, h, w, 0, 0, 0)
}

func newFittings(company string) (fittings, error) {
	cube, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		return fittings{}, err
	}
	rounded, err := csg.RoundedBox(vec{X: 1, Y: 1, Z: 1}, .09, 2)
	if err != nil {
		return fittings{}, err
	}
	disc, err := csg.Cylinder(.5, 1, 16)
	if err != nil {
		return fittings{}, err
	}
	leaf, err := csg.Sphere(.5, 8, 5)
	if err != nil {
		return fittings{}, err
	}
	return fittings{cube: cube, round: rounded.ToMesh().Mesh, disc: disc.ToMesh().Mesh, leaf: leaf.ToMesh().Mesh, company: company}, nil
}

func (b *fittings) attach(scene *scenemodel.Built, parent *scene3d.Node, object, name string) error {
	if parent == nil || len(b.colors) == 0 {
		return fmt.Errorf("missing studio detail anchor or geometry: %s", name)
	}
	node := scene3d.NewNode("detail_" + name)
	node.SetLocalBounds(b.mesh.Bounds())
	if err := parent.AddChild(node); err != nil {
		return err
	}
	part := scenemodel.Part{Mesh: b.mesh, MeshID: uint32(scene.Meshes), MaterialID: uint32(scene.Materials), VertexColors: b.colors, Material: scenemodel.Material{BaseColor: linearTint(0xffffff), Roughness: .52}}
	scene.Meshes++
	scene.Materials++
	shadow := render3d.ShadowOn
	if name == "canopy" || name == "roofs" || strings.HasPrefix(name, "eave") || strings.HasPrefix(name, "district") {
		shadow = render3d.ShadowOff
	}
	scene.Drawables = append(scene.Drawables, &scenemodel.Drawable{Object: object, Node: node, Parts: []scenemodel.Part{part}, Shadow: shadow})
	b.mesh, b.colors, b.origin, b.yaw = render3d.Mesh{}, nil, vec{}, 0
	return nil
}

func fitStorey(scene *scenemodel.Built, layout *officeLayout, company string) error {
	company = companyLook(company)
	b, err := newFittings(company)
	if err != nil {
		return err
	}
	pillow, err := csg.Sphere(.5, 28, 16)
	if err != nil {
		return err
	}
	b.cushion = pillow.ToMesh().Mesh
	// A superellipsoid has a soft rectangular silhouette and a convex centre. Transform normals with the inverse Jacobian.
	soft := func(v float32) float32 { return float32(math.Copysign(math.Sqrt(math.Abs(float64(v)*.5)), float64(v))) }
	for i, v := range b.cushion.Positions {
		y, z := soft(v.Y), soft(v.Z)
		b.cushion.Positions[i] = vec{X: v.X, Y: y, Z: z}
		b.cushion.Normals[i] = vec{X: v.X, Y: 4 * v.Y * absf(y), Z: 4 * v.Z * absf(z)}.Norm()
	}
	display := finishSurfaces(scene, company)
	if err := refineOfficeMeshes(scene); err != nil {
		return err
	}
	flush := func(parent *scene3d.Node, object, name string) error {
		return b.attach(scene, parent, object, name)
	}
	for _, room := range layout.Rooms {
		key := "room_" + room.ID
		root := scene.Objects[key]
		root.SetPosition(room.frame().origin)
		equipRoom(scene, room, company)
		vacateSeats(scene, room)
		b.room(room)
		b.origin, b.yaw = vec{}, 0
		panels := b.stations(room)
		if err := flush(scene.Objects[key], key, room.ID); err != nil {
			return err
		}
		for _, panel := range panels {
			panel.mount(scene, &b, display)
		}
		if room.level == 3 && room.ID == "meeting" {
			b.vocalBooth()
			if err := flush(root, key, "vocal"); err != nil {
				return err
			}
			b.box(0x78acc2, 2.54, 1.54, -.94, .018, 1.18, 1.94)
			if err := flush(root, key, "glass"); err != nil {
				return err
			}
			glass := &scene.Drawables[len(scene.Drawables)-1].Parts[0].Material
			glass.BaseColor.W = .22
			glass.AlphaMode = render3d.AlphaBlend
			for i, name := range []string{"boothA", "boothB"} {
				b.boothDoor(i)
				if err := flush(root, key, name); err != nil {
					return err
				}
			}
		}
	}
	floor := scene.Objects["office_floor"]
	b.atrium()
	if layout.level >= 2 {
		tint := []int{0, 0, 0x26758b, 0xc27949, 0x5968b3}[layout.level]
		for _, x := range layout.Lifts {
			// The lobby faces +Z. Right-hand strokes are on the negative X side.
			z := layout.Bounds.Max[1] + .103
			x -= .06
			for segment, on := range []string{"", "", "1101101", "0111100", "1011101"}[layout.level] {
				if on != '1' {
					continue
				}
				switch segment {
				case 0, 3, 6:
					b.box(ice, x, 2.54-float32(segment/3)*.055, z, .086, .016, .006)
				default:
					dx, dy := float32(-.034), float32(2.512)
					if segment == 2 || segment == 5 {
						dx = -dx
					}
					if segment == 4 || segment == 5 {
						dy -= .055
					}
					b.box(ice, x+dx, dy, z, .017, .047, .006)
				}
			}
		}
		for _, r := range layout.Rooms {
			at := r.at(r.Doorway)
			b.box(tint, at.X, .022, at.Z, 1.32, .004, .11)
			for j := 0; j <= layout.level; j++ {
				b.box(tint, at.X-.58+.16*float32(j), .022, at.Z+.16, .09, .004, .12)
			}
		}
	}
	if layout.level == 3 {
		// The creative wing uses warm timber between the art and animation bays.
		b.box(0xab8563, -16.75, .012, 10.2, 4.01, .006, 4.78)
		for i := range 15 {
			b.box(0x785844, -18.506+float32(i)*.25, .016, 10.2, .008, .002, 4.76)
		}
	} else if layout.level == 4 {
		// A continuous service lane joins the two test entrances without blocking the lifts.
		for _, x := range []float32{15.34, 15.66} {
			b.box(teal, x, .017, 0, .06, .003, 10.2)
		}
		for _, z := range []float32{-5.1, 5.1} {
			b.box(teal, 18.2, .017, z, 11.4, .003, .08)
			for _, x := range []float32{12.5, 15.5, 23.9} {
				b.cylinder(ice, x, .021, z, .33, .004)
			}
		}
	} else if layout.level > 0 {
		// Follow the two main production runs, terminating at the department entrances.
		color := []int{0, 0xc79242, 0x23919a}[layout.level]
		for _, room := range layout.Rooms {
			if room.Kind != "desk" {
				continue
			}
			entry := room.at(room.Doorway)
			b.box(color, entry.X, .017, entry.Z, 1.4, .005, .12)
			for k := range 3 {
				b.box(color, entry.X-.56+float32(k)*.56, .017, entry.Z-.22, .36, .005, .06)
			}
		}
	} else {
		// A shared exhibition floor connects the scale model, artwork and playable preview.
		b.box(0xd5c4ae, 0, .017, -10.2, 26, .003, 5.04)
		for _, z := range []float32{-12.63, -7.77} {
			b.box(brass, 0, .021, z, 26, .003, .055)
		}
		for _, x := range []float32{-10, 0, 10} {
			b.cylinder(0x344456, x, .023, -10.5, 4.22, .004)
			b.cylinder(brass, x, .026, -10.5, 4.08, .003)
			b.cylinder(0x24344b, x, .029, -10.5, 4.01, .003)
		}
	}
	if err := flush(floor, "office_floor", "atrium"); err != nil {
		return err
	}
	b.rooftops(scene)
	if err := flush(floor, "office_floor", "roofs"); err != nil {
		return err
	}
	for side := range 4 {
		b.eave(side, layout)
	}
	if err := flush(floor, "office_floor", "eaveRing"); err != nil {
		return err
	}
	b.box(0xbcc6ca, liftCenter(), ceilingY+.17, layout.Bounds.Max[1]-1.14, 6.45, .24, 2.06)
	b.box(graphite, liftCenter(), ceilingY+.302, layout.Bounds.Max[1]-1.14, 6.22, .024, 1.84)
	for _, x := range layout.Lifts {
		b.box(0x879ba6, x, ceilingY+.344, layout.Bounds.Max[1]-1.14, 2.57, .06, 1.62)
	}
	if err := flush(floor, "office_floor", "eaveLift"); err != nil {
		return err
	}
	b.roofDeck()
	b.canopy(layout)
	if layout.level == 3 {
		room, _ := layout.room("meeting")
		b.origin = room.frame().origin
		b.box(0x29384a, 3.38, 2.81, -.97, 1.82, .09, 2.73)
		for i := range 5 {
			b.trim(0x434d60, 3.38, 2.735, -1.82+.42*float32(i), 1.48, .08, .36)
		}
		b.origin = vec{}
	}
	if err := flush(scene.Objects["office_ceiling"], "office_ceiling", "canopy"); err != nil {
		return err
	}
	for i := range 4 {
		b.district(i)
		if err := flush(floor, "office_floor", fmt.Sprintf("district%d", i)); err != nil {
			return err
		}
	}
	return nil
}

// Preserve the facial morph topology and the inexpensive distant staff rigs. Smooth the active cast with the engine's skin-aware Loop implementation.
func refineOfficeMeshes(scene *scenemodel.Built) error {
	furniture := map[uint32]render3d.Mesh{}
	for _, d := range scene.Drawables {
		if strings.HasPrefix(d.Object, "prop_") || (d.Skin == nil && !strings.HasPrefix(d.Object, "staff_")) {
			for i := range d.Parts {
				p := &d.Parts[i]
				switch d.Node.Name {
				case "sofa", "sofa_long", "beanbag_jade", "beanbag_rose", "beanbag_gold", "chair", "round_table", "plant", "coat", "cuffL", "cuffR", "shoeL", "shoeR", "bootL", "bootR", "armL", "armR", "legL", "legR":
					mesh, ok := furniture[p.MeshID]
					if !ok {
						var err error
						mesh, err = p.Mesh.Subdivide(1)
						if err != nil {
							return fmt.Errorf("smooth %s: %w", d.Node.Name, err)
						}
						// Subdivide regenerates tangents towards increasing V. Match scenemodel's glTF normal map convention (+Y points towards decreasing V).
						if p.Material.NormalTexture != nil {
							for k := range mesh.Tangents {
								mesh.Tangents[k].W *= -1
							}
						}
						furniture[p.MeshID] = mesh
					}
					p.Mesh = mesh
				}
			}
			continue
		}
		if d.Skin == nil || strings.HasPrefix(d.Object, "staff_") {
			continue
		}
		for i := range d.Parts {
			p := &d.Parts[i]
			if p.Skin == nil || p.Material.Unlit || len(p.VertexColors) > 0 || len(p.Mesh.Indices) < 300 {
				continue
			}
			m := p.Mesh
			fine, err := render3d.SubdivideSkinned(render3d.SkinnedMesh{Positions: m.Positions, Normals: m.Normals, Indices: m.Indices, UVs: m.UVs, UV2s: m.UV2s, Tangents: m.Tangents, Joints: p.Skin.Joints, Weights: p.Skin.Weights, JointCount: len(d.Skin.Joints)}, 1)
			if err != nil {
				return fmt.Errorf("smooth %s: %w", d.Object, err)
			}
			p.Mesh = render3d.Mesh{Positions: fine.Positions, Normals: fine.Normals, Indices: fine.Indices, UVs: fine.UVs, UV2s: fine.UV2s, Tangents: fine.Tangents}
			p.Skin = &scenemodel.PartSkin{Joints: fine.Joints, Weights: fine.Weights}
		}
	}
	return nil
}

// Both meshes inherit visibility, picking identity and motion from the authored prop.
type furnitureDistance struct {
	far     *scene3d.Node
	distant bool
}

func furnitureSources(scene *scenemodel.Built) map[uint32]render3d.Mesh {
	sources := map[uint32]render3d.Mesh{}
	for _, d := range scene.Drawables {
		if d.Skin != nil || !strings.HasPrefix(d.Object, "prop_") || len(d.Node.Children()) != 0 {
			continue
		}
		switch d.Node.Name {
		case "chair", "plant", "sofa", "sofa_long", "round_table", "beanbag_jade", "beanbag_rose", "beanbag_gold":
			for _, p := range d.Parts {
				sources[p.MeshID] = p.Mesh
			}
		}
	}
	return sources
}

func addFurnitureDistance(scene *scenemodel.Built, sources map[uint32]render3d.Mesh) error {
	ids := map[uint32]uint32{}
	for _, d := range scene.Drawables {
		if len(d.Parts) == 0 || d.Skin != nil || !strings.HasPrefix(d.Object, "prop_") || len(d.Node.Children()) != 0 {
			continue
		}
		if m, ok := sources[d.Parts[0].MeshID]; !ok || len(m.Indices) >= len(d.Parts[0].Mesh.Indices) {
			continue
		}
		parent := d.Node
		far := *d
		far.Parts = append([]scenemodel.Part(nil), d.Parts...)
		for i := range far.Parts {
			p := &far.Parts[i]
			m, ok := sources[p.MeshID]
			if !ok {
				return fmt.Errorf("missing original geometry for %s", d.Object)
			}
			id, ok := ids[p.MeshID]
			if !ok {
				id = uint32(scene.Meshes)
				scene.Meshes++
				ids[p.MeshID] = id
			}
			p.MeshID, p.Mesh = id, m
		}
		near, low := scene3d.NewNode(parent.Name), scene3d.NewNode(parent.Name)
		for _, child := range []*scene3d.Node{near, low} {
			child.Layer = parent.Layer
			child.SetLocalBounds(parent.LocalBounds)
			if err := parent.AddChild(child); err != nil {
				return err
			}
		}
		near.UserData = &furnitureDistance{far: low}
		low.SetEnabled(false)
		d.Node, far.Node = near, low
		scene.Drawables = append(scene.Drawables, &far)
	}
	return nil
}
