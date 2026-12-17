package studio

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/game/pkg/world3d/csg"
)

// Static fittings share a single indexed mesh per room, inheriting its visibility and lighting.
type fittings struct {
	mesh                             render3d.Mesh
	colors                           []math3d.Vec4
	origin                           vec
	yaw                              float32
	cube, round, disc, leaf, cushion render3d.Mesh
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

func fitStorey(scene *scenemodel.Built, layout *officeLayout) error {
	cube, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		return err
	}
	rounded, err := csg.RoundedBox(vec{X: 1, Y: 1, Z: 1}, .09, 2)
	if err != nil {
		return err
	}
	disc, err := csg.Cylinder(.5, 1, 16)
	if err != nil {
		return err
	}
	leaf, err := csg.Sphere(.5, 8, 5)
	if err != nil {
		return err
	}
	b := fittings{cube: cube, round: rounded.ToMesh().Mesh, disc: disc.ToMesh().Mesh, leaf: leaf.ToMesh().Mesh}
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
	display := finishSurfaces(scene)
	if err := refineOfficeMeshes(scene); err != nil {
		return err
	}
	flush := func(parent *scene3d.Node, object, name string) error {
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
		if name == "canopy" || name == "roofs" || strings.HasPrefix(name, "district") {
			shadow = render3d.ShadowOff
		}
		scene.Drawables = append(scene.Drawables, &scenemodel.Drawable{Object: object, Node: node, Parts: []scenemodel.Part{part}, Shadow: shadow})
		b.mesh, b.colors, b.origin, b.yaw = render3d.Mesh{}, nil, vec{}, 0
		return nil
	}
	for _, room := range layout.Rooms {
		key := "room_" + room.ID
		root := scene.Objects[key]
		root.SetPosition(room.frame().origin)
		equipRoom(scene, room)
		b.room(room)
		b.origin, b.yaw = vec{}, 0
		panels := b.stations(room)
		if err := flush(scene.Objects[key], key, room.ID); err != nil {
			return err
		}
		for _, panel := range panels {
			panel.mount(scene, &b, display)
		}
	}
	floor := scene.Objects["office_floor"]
	b.atrium()
	if err := flush(floor, "office_floor", "atrium"); err != nil {
		return err
	}
	b.rooftops(scene)
	if err := flush(floor, "office_floor", "roofs"); err != nil {
		return err
	}
	b.canopy(layout)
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
						furniture[p.MeshID] = mesh
					}
					p.Mesh = mesh
				}
			}
			continue
		}
		if d.Skin == nil || strings.HasPrefix(d.Object, "staff_") || d.Node.Name == "expressionFace" {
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
