package studio

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"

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

var linearByteLUT = func() (lut [256]float32) {
	for i := range lut {
		lut[i] = float32(math.Pow(float64(i)/255, 2.2))
	}
	return lut
}()

func linearTint(rgb int) math3d.Vec4 {
	return math3d.Vec4{X: linearByteLUT[(rgb>>16)&255], Y: linearByteLUT[(rgb>>8)&255], Z: linearByteLUT[rgb&255], W: 1}
}

func (b *fittings) place(shape *render3d.Mesh, tint int, x, y, z, w, h, d, pitch, yaw, roll float32) {
	var center vec
	if b.yaw == 0 {
		center = vec{X: b.origin.X + x, Y: b.origin.Y + y, Z: b.origin.Z + z}
	} else {
		center = b.origin.Add(frame{yaw: b.yaw}.turn(vec{X: x, Y: y, Z: z}))
	}
	base := uint32(len(b.mesh.Positions))
	nVerts := len(shape.Positions)
	b.mesh.Positions = slices.Grow(b.mesh.Positions, nVerts)
	b.mesh.Normals = slices.Grow(b.mesh.Normals, nVerts)
	b.colors = slices.Grow(b.colors, nVerts)
	b.mesh.Indices = slices.Grow(b.mesh.Indices, len(shape.Indices))
	color := linearTint(tint)
	invW, invH, invD := 1/w, 1/h, 1/d
	if pitch == 0 && yaw == 0 && b.yaw == 0 && roll == 0 {
		for i, v := range shape.Positions {
			n := shape.Normals[i]
			b.mesh.Positions = append(b.mesh.Positions, vec{X: center.X + v.X*w, Y: center.Y + v.Y*h, Z: center.Z + v.Z*d})
			b.mesh.Normals = append(b.mesh.Normals, vec{X: n.X * invW, Y: n.Y * invH, Z: n.Z * invD}.Norm())
			b.colors = append(b.colors, color)
		}
	} else {
		q := math3d.QuatFromEuler(pitch, yaw+b.yaw, roll)
		for i, v := range shape.Positions {
			n := shape.Normals[i]
			point := q.RotateVec3(vec{X: v.X * w, Y: v.Y * h, Z: v.Z * d})
			normal := q.RotateVec3(vec{X: n.X * invW, Y: n.Y * invH, Z: n.Z * invD}.Norm())
			b.mesh.Positions = append(b.mesh.Positions, center.Add(point))
			b.mesh.Normals = append(b.mesh.Normals, normal)
			b.colors = append(b.colors, color)
		}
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

var (
	fittingsShapesOnce sync.Once
	fittingsBaseShapes struct {
		cube, round, disc, leaf, cushion render3d.Mesh
		err                              error
	}
)

func loadFittingsShapes() error {
	fittingsShapesOnce.Do(func() {
		cube, err := scenemodel.PrimitiveMesh("box")
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		rounded, err := csg.RoundedBox(vec{X: 1, Y: 1, Z: 1}, .09, 2)
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		disc, err := csg.Cylinder(.5, 1, 16)
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		leaf, err := csg.Sphere(.5, 8, 5)
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		pillow, err := csg.Sphere(.5, 28, 16)
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		cushion := pillow.ToMesh().Mesh
		// A superellipsoid has a soft rectangular silhouette and a convex centre. Transform normals with the inverse Jacobian.
		soft := func(v float32) float32 { return float32(math.Copysign(math.Sqrt(math.Abs(float64(v)*.5)), float64(v))) }
		for i, v := range cushion.Positions {
			y, z := soft(v.Y), soft(v.Z)
			cushion.Positions[i] = vec{X: v.X, Y: y, Z: z}
			cushion.Normals[i] = vec{X: v.X, Y: 4 * v.Y * absf(y), Z: 4 * v.Z * absf(z)}.Norm()
		}
		fittingsBaseShapes.cube = cube
		fittingsBaseShapes.round = rounded.ToMesh().Mesh
		fittingsBaseShapes.disc = disc.ToMesh().Mesh
		fittingsBaseShapes.leaf = leaf.ToMesh().Mesh
		fittingsBaseShapes.cushion = cushion
	})
	return fittingsBaseShapes.err
}

func newFittings(company string) (fittings, error) {
	if err := loadFittingsShapes(); err != nil {
		return fittings{}, err
	}
	return fittings{
		cube:    fittingsBaseShapes.cube,
		round:   fittingsBaseShapes.round,
		disc:    fittingsBaseShapes.disc,
		leaf:    fittingsBaseShapes.leaf,
		cushion: fittingsBaseShapes.cushion,
		company: company,
	}, nil
}

type fittingCacheKey struct {
	level   int
	upper   bool
	hires   int
	company string
	name    string
}

type cachedFitting struct {
	mesh   render3d.Mesh
	colors []math3d.Vec4
	bounds math3d.AABB
	panels []stationPanel
}

var fittingMeshCache sync.Map // fittingCacheKey -> *cachedFitting

func attachFittingMesh(scene *scenemodel.Built, parent *scene3d.Node, object, name string, mesh render3d.Mesh, colors []math3d.Vec4, bounds math3d.AABB) error {
	if parent == nil || len(colors) == 0 {
		return fmt.Errorf("missing studio detail anchor or geometry: %s", name)
	}
	node := scene3d.NewNode("detail_" + name)
	node.SetLocalBounds(bounds)
	if err := parent.AddChild(node); err != nil {
		return err
	}
	part := scenemodel.Part{Mesh: mesh, MeshID: uint32(scene.Meshes), MaterialID: uint32(scene.Materials), VertexColors: colors, Material: scenemodel.Material{BaseColor: linearTint(0xffffff), Roughness: .52}}
	scene.Meshes++
	scene.Materials++
	shadow := render3d.ShadowOn
	if name == "canopy" || name == "roofs" || strings.HasPrefix(name, "eave") || strings.HasPrefix(name, "district") {
		shadow = render3d.ShadowOff
	}
	scene.Drawables = append(scene.Drawables, &scenemodel.Drawable{Object: object, Node: node, Parts: []scenemodel.Part{part}, Shadow: shadow})
	return nil
}

func (b *fittings) attach(scene *scenemodel.Built, parent *scene3d.Node, object, name string) error {
	if parent == nil || len(b.colors) == 0 {
		return fmt.Errorf("missing studio detail anchor or geometry: %s", name)
	}
	bounds := b.mesh.Bounds()
	err := attachFittingMesh(scene, parent, object, name, b.mesh, b.colors, bounds)
	b.mesh, b.colors, b.origin, b.yaw = render3d.Mesh{}, nil, vec{}, 0
	return err
}

func fitStorey(scene *scenemodel.Built, layout *officeLayout, company string) error {
	company = companyLook(company)
	b, err := newFittings(company)
	if err != nil {
		return err
	}
	display := finishSurfaces(scene, company)
	if err := refineOfficeMeshes(scene); err != nil {
		return err
	}
	useCache := activeAssets.Load() == nil
	attachCached := func(parent *scene3d.Node, object, name string, upper bool, hires int, buildFn func() []stationPanel) ([]stationPanel, error) {
		key := fittingCacheKey{level: layout.level, upper: upper, hires: hires, company: company, name: name}
		if useCache {
			if v, ok := fittingMeshCache.Load(key); ok {
				cf := v.(*cachedFitting)
				if err := attachFittingMesh(scene, parent, object, name, cf.mesh, cf.colors, cf.bounds); err != nil {
					return nil, err
				}
				return cf.panels, nil
			}
		}
		panels := buildFn()
		mesh, colors := b.mesh, b.colors
		bounds := mesh.Bounds()
		if err := attachFittingMesh(scene, parent, object, name, mesh, colors, bounds); err != nil {
			b.mesh, b.colors, b.origin, b.yaw = render3d.Mesh{}, nil, vec{}, 0
			return nil, err
		}
		b.mesh, b.colors, b.origin, b.yaw = render3d.Mesh{}, nil, vec{}, 0
		if useCache {
			fittingMeshCache.LoadOrStore(key, &cachedFitting{mesh: mesh, colors: colors, bounds: bounds, panels: panels})
		}
		return panels, nil
	}
	propsByRoom := indexRoomProps(scene)
	for _, room := range layout.Rooms {
		key := "room_" + room.ID
		root := scene.Objects[key]
		root.SetPosition(room.frame().origin)
		props := propsByRoom[room.ID]
		equipRoomWith(scene, room, company, props)
		vacateSeatsWith(scene, room, props)
		panels, err := attachCached(root, key, room.ID, room.upper, room.furnished(), func() []stationPanel {
			b.room(room)
			b.origin, b.yaw = vec{}, 0
			return b.stations(room)
		})
		if err != nil {
			return err
		}
		for _, panel := range panels {
			panel.mount(scene, &b, display)
		}
		if room.level == 3 && room.ID == "meeting" {
			if _, err := attachCached(root, key, "vocal", room.upper, 0, func() []stationPanel {
				b.vocalBooth()
				return nil
			}); err != nil {
				return err
			}
			if _, err := attachCached(root, key, "glass", room.upper, 0, func() []stationPanel {
				b.box(0x78acc2, 2.54, 1.54, -.94, .018, 1.18, 1.94)
				return nil
			}); err != nil {
				return err
			}
			glass := &scene.Drawables[len(scene.Drawables)-1].Parts[0].Material
			glass.BaseColor.W = .22
			glass.AlphaMode = render3d.AlphaBlend
			for i, name := range []string{"boothA", "boothB"} {
				idx := i
				if _, err := attachCached(root, key, name, room.upper, 0, func() []stationPanel {
					b.boothDoor(idx)
					return nil
				}); err != nil {
					return err
				}
			}
		}
	}
	floor := scene.Objects["office_floor"]
	floorUpper := layout.level > 0
	if _, err := attachCached(floor, "office_floor", "atrium", floorUpper, 0, func() []stationPanel {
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
		return nil
	}); err != nil {
		return err
	}
	if _, err := attachCached(floor, "office_floor", "roofs", floorUpper, 0, func() []stationPanel {
		b.rooftops(scene)
		return nil
	}); err != nil {
		return err
	}
	if _, err := attachCached(floor, "office_floor", "eaveRing", floorUpper, 0, func() []stationPanel {
		for side := range 4 {
			b.eave(side, layout)
		}
		return nil
	}); err != nil {
		return err
	}
	if _, err := attachCached(floor, "office_floor", "eaveLift", floorUpper, 0, func() []stationPanel {
		b.box(0xbcc6ca, liftCenter(), ceilingY+.17, layout.Bounds.Max[1]-1.14, 6.45, .24, 2.06)
		b.box(graphite, liftCenter(), ceilingY+.302, layout.Bounds.Max[1]-1.14, 6.22, .024, 1.84)
		for _, x := range layout.Lifts {
			b.box(0x879ba6, x, ceilingY+.344, layout.Bounds.Max[1]-1.14, 2.57, .06, 1.62)
		}
		return nil
	}); err != nil {
		return err
	}
	if _, err := attachCached(scene.Objects["office_ceiling"], "office_ceiling", "canopy", floorUpper, 0, func() []stationPanel {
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
		return nil
	}); err != nil {
		return err
	}
	for i := range 4 {
		idx := i
		if _, err := attachCached(floor, "office_floor", fmt.Sprintf("district%d", i), floorUpper, 0, func() []stationPanel {
			b.district(idx)
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

type rigidSubdivKey struct {
	posPtr    *vec
	posLen    int
	idxLen    int
	hasNormal bool
}

type skinnedSubdivKey struct {
	posPtr     *vec
	posLen     int
	idxLen     int
	jointCount int
}

type skinnedSubdivVal struct {
	mesh render3d.Mesh
	skin *scenemodel.PartSkin
}

var (
	rigidSubdivCache   sync.Map // map[rigidSubdivKey]render3d.Mesh
	skinnedSubdivCache sync.Map // map[skinnedSubdivKey]skinnedSubdivVal
)

// Preserve the facial morph topology and the inexpensive distant staff rigs. Smooth the active cast with the engine's skin-aware Loop implementation.
func refineOfficeMeshes(scene *scenemodel.Built) error {
	useCache := activeAssets.Load() == nil

	type rigidJob struct {
		meshID    uint32
		nodeName  string
		src       render3d.Mesh
		hasNormal bool
		cacheKey  rigidSubdivKey
		parts     []*scenemodel.Part
		out       render3d.Mesh
		err       error
	}
	type skinnedJob struct {
		nodeName   string
		srcMesh    render3d.Mesh
		srcSkin    *scenemodel.PartSkin
		parts      []*scenemodel.Part
		jointCount int
		cacheKey   skinnedSubdivKey
		outMesh    render3d.Mesh
		outSkin    *scenemodel.PartSkin
		err        error
	}

	furniture := map[uint32]render3d.Mesh{}
	rigidJobsByID := map[uint32]*rigidJob{}
	skinnedJobsByKey := map[skinnedSubdivKey]*skinnedJob{}
	var rigidJobs []*rigidJob
	var skinnedJobs []*skinnedJob

	for _, d := range scene.Drawables {
		if strings.HasPrefix(d.Object, "prop_") || (d.Skin == nil && !strings.HasPrefix(d.Object, "staff_")) {
			for i := range d.Parts {
				p := &d.Parts[i]
				switch d.Node.Name {
				case "sofa", "sofa_long", "beanbag_jade", "beanbag_rose", "beanbag_gold", "chair", "round_table", "plant", "coat", "cuffL", "cuffR", "shoeL", "shoeR", "bootL", "bootR", "armL", "armR", "legL", "legR":
					if mesh, ok := furniture[p.MeshID]; ok {
						p.Mesh = mesh
						continue
					}
					if job, ok := rigidJobsByID[p.MeshID]; ok {
						job.parts = append(job.parts, p)
						continue
					}
					var cacheKey rigidSubdivKey
					if useCache && len(p.Mesh.Positions) > 0 {
						cacheKey = rigidSubdivKey{
							posPtr:    &p.Mesh.Positions[0],
							posLen:    len(p.Mesh.Positions),
							idxLen:    len(p.Mesh.Indices),
							hasNormal: p.Material.NormalTexture != nil,
						}
						if cached, hit := rigidSubdivCache.Load(cacheKey); hit {
							mesh := cached.(render3d.Mesh)
							furniture[p.MeshID] = mesh
							p.Mesh = mesh
							continue
						}
					}
					job := &rigidJob{
						meshID:    p.MeshID,
						nodeName:  d.Node.Name,
						src:       p.Mesh,
						hasNormal: p.Material.NormalTexture != nil,
						cacheKey:  cacheKey,
						parts:     []*scenemodel.Part{p},
					}
					rigidJobsByID[p.MeshID] = job
					rigidJobs = append(rigidJobs, job)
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
			var cacheKey skinnedSubdivKey
			if len(m.Positions) > 0 {
				cacheKey = skinnedSubdivKey{
					posPtr:     &m.Positions[0],
					posLen:     len(m.Positions),
					idxLen:     len(m.Indices),
					jointCount: len(d.Skin.Joints),
				}
				if job, ok := skinnedJobsByKey[cacheKey]; ok {
					job.parts = append(job.parts, p)
					continue
				}
				if useCache {
					if cached, hit := skinnedSubdivCache.Load(cacheKey); hit {
						val := cached.(skinnedSubdivVal)
						p.Mesh, p.Skin = val.mesh, val.skin
						continue
					}
				}
			}
			job := &skinnedJob{
				nodeName:   d.Node.Name,
				srcMesh:    m,
				srcSkin:    p.Skin,
				parts:      []*scenemodel.Part{p},
				jointCount: len(d.Skin.Joints),
				cacheKey:   cacheKey,
			}
			if cacheKey.posPtr != nil {
				skinnedJobsByKey[cacheKey] = job
			}
			skinnedJobs = append(skinnedJobs, job)
		}
	}

	totalJobs := len(rigidJobs) + len(skinnedJobs)
	if totalJobs == 0 {
		return nil
	}
	workers := min(totalJobs, runtime.GOMAXPROCS(0))
	if workers <= 1 {
		for _, job := range rigidJobs {
			mesh, err := job.src.Subdivide(1)
			if err != nil {
				return fmt.Errorf("smooth %s: %w", job.nodeName, err)
			}
			if job.hasNormal {
				for k := range mesh.Tangents {
					mesh.Tangents[k].W *= -1
				}
			}
			job.out = mesh
		}
		for _, job := range skinnedJobs {
			m := job.srcMesh
			fine, err := render3d.SubdivideSkinned(render3d.SkinnedMesh{Positions: m.Positions, Normals: m.Normals, Indices: m.Indices, UVs: m.UVs, UV2s: m.UV2s, Tangents: m.Tangents, Joints: job.srcSkin.Joints, Weights: job.srcSkin.Weights, JointCount: job.jointCount}, 1)
			if err != nil {
				return fmt.Errorf("smooth %s: %w", job.nodeName, err)
			}
			job.outMesh = render3d.Mesh{Positions: fine.Positions, Normals: fine.Normals, Indices: fine.Indices, UVs: fine.UVs, UV2s: fine.UV2s, Tangents: fine.Tangents}
			job.outSkin = &scenemodel.PartSkin{Joints: fine.Joints, Weights: fine.Weights}
		}
	} else {
		work := make(chan int, totalJobs)
		for i := range totalJobs {
			work <- i
		}
		close(work)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for idx := range work {
					if idx < len(rigidJobs) {
						job := rigidJobs[idx]
						mesh, err := job.src.Subdivide(1)
						if err != nil {
							job.err = fmt.Errorf("smooth %s: %w", job.nodeName, err)
							continue
						}
						if job.hasNormal {
							for k := range mesh.Tangents {
								mesh.Tangents[k].W *= -1
							}
						}
						job.out = mesh
					} else {
						job := skinnedJobs[idx-len(rigidJobs)]
						m := job.srcMesh
						fine, err := render3d.SubdivideSkinned(render3d.SkinnedMesh{Positions: m.Positions, Normals: m.Normals, Indices: m.Indices, UVs: m.UVs, UV2s: m.UV2s, Tangents: m.Tangents, Joints: job.srcSkin.Joints, Weights: job.srcSkin.Weights, JointCount: job.jointCount}, 1)
						if err != nil {
							job.err = fmt.Errorf("smooth %s: %w", job.nodeName, err)
							continue
						}
						job.outMesh = render3d.Mesh{Positions: fine.Positions, Normals: fine.Normals, Indices: fine.Indices, UVs: fine.UVs, UV2s: fine.UV2s, Tangents: fine.Tangents}
						job.outSkin = &scenemodel.PartSkin{Joints: fine.Joints, Weights: fine.Weights}
					}
				}
			}()
		}
		wg.Wait()
	}

	for _, job := range rigidJobs {
		if job.err != nil {
			return job.err
		}
		if useCache && job.cacheKey.posPtr != nil {
			rigidSubdivCache.Store(job.cacheKey, job.out)
		}
		for _, p := range job.parts {
			p.Mesh = job.out
		}
	}
	for _, job := range skinnedJobs {
		if job.err != nil {
			return job.err
		}
		if useCache && job.cacheKey.posPtr != nil {
			skinnedSubdivCache.Store(job.cacheKey, skinnedSubdivVal{mesh: job.outMesh, skin: job.outSkin})
		}
		for _, p := range job.parts {
			p.Mesh = job.outMesh
			p.Skin = job.outSkin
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
