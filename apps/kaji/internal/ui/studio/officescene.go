package studio

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

type leaderRoomNode struct {
	id   string
	node *scene3d.Node
}

type roomLamp struct {
	room string
	node *scene3d.Node
}

type displayPanel struct {
	mat      *scenemodel.Material
	kind     string
	isDevice bool
	isBuild  bool
}

type roomDisplayGroup struct {
	room   string
	panels []displayPanel
}

type rigidCullEntry struct {
	box     math3d.AABB
	center  vec
	lod     *furnitureDistance
	dynamic bool
}

type rigidCullGroup struct {
	box        math3d.AABB
	start, end int
}

type pickablePart struct {
	mesh       render3d.Mesh
	meshBounds math3d.AABB
	texName    string
	hasTex     bool
}

type pickableGroup struct {
	room       string
	box        math3d.AABB
	start, end int
}

type pickableEntry struct {
	drawable   *scenemodel.Drawable
	room       string
	station    bool
	dynamic    bool
	bounds     math3d.AABB
	invWorld   math3d.Mat4
	invOK      bool
	invReady   bool
	parts      []pickablePart
	partsReady bool
}

// officeScene holds the office floor's scene nodes and lighting state.
type officeScene struct {
	// Twelve departments plus a possible visiting crew, reused sequentially by lighting and posing.
	crewScratch    [13]Crew
	feeds          map[string]*roomFeed
	reportKeyValid bool
	lastReportKey  reportSyncKey
	displays       map[string][]*scenemodel.Material
	displayList    []roomDisplayGroup
	// office are the floor, room sets and office lights, shown only in office mode.
	office       []*scene3d.Node
	rigid        []*scene3d.Node
	rigidCull    []rigidCullEntry
	rigidGroups  []rigidCullGroup
	rigidDynamic []int
	// campus are the open-air backdrop, the old room sets and the campus lights, hidden in office mode.
	campus []*scene3d.Node
	// Cached direct node pointers for per-frame pose() and sceneMode().
	star, spirit, wingL, wingR *scene3d.Node
	hall, garden, bay          *scene3d.Node
	officeCeiling              *scene3d.Node
	horizon, sunlight, bounce  *scene3d.Node
	petals                     [24]*scene3d.Node
	shades                     [5]*scene3d.Node
	ceoNode                    *scene3d.Node
	ceoRig                     *rig
	castNodes                  [len(staffModels)]*scene3d.Node
	castRigs                   [len(staffModels)]*rig
	leaderRooms                []leaderRoomNode
	// staff are the staff pool and their blob shadows; pose.go shows them in office mode, campus mode keeps them hidden.
	staff [len(staffModels)][]staffActor
	// lamps are the room lamps by room id.
	lamps    map[string]*scene3d.Node
	lampList []roomLamp
	// paint is every material of each room's model with its lit colour, so an empty room can be darkened and lit again; dark is which rooms are darkened now.
	paint map[string][]roomPaint
	dark  map[string]bool
	// strips are each desk's status strips by room and seat; the active typist's pulses (typingStrip).
	strips        map[string]*[4][]roomPaint
	stripActive   map[string]*uint8
	terraceLeaves [2]*scene3d.Node
	liftLeaves    [2][2]*scene3d.Node
	liftDigits    [2][2]*scene3d.Node
	liftOpen      [2]float32
	liftBounds    math3d.AABB
	liftSurfaces  []*scenemodel.Material
	liftInit      bool
	liftFaded     bool
	walls         []cutWall
	doorAt        float32
	booth         [2]*scene3d.Node
	reserve       []reserveChair
	// pickables caches filtered office drawables for pickObject.
	pickables       []pickableEntry
	pickableGroups  []pickableGroup
	pickableDynamic []int
	pickablesReady  bool
	// ambient is the scene's own ambient intensity, which campus mode keeps.
	ambient        float32
	wood           []roomPaint
	evening, upper bool
	finish         int
	furniture      [3]*scene3d.Node
	plants         [2]*scene3d.Node
	// stats reports render statistics every statsEvery when KAJI_STUDIO_STATS=1.
	stats    bool
	reported time.Time
	// cpu and cpuPeak are the total and the longest CPU time render spent on the frames since the last report (posing, skinning and recording included), frames how many there were.
	cpu, cpuPeak time.Duration
	frames       int
}

// roomPaint is one material of a room's model and the colour it has with the lights on.
type roomPaint struct {
	m        *scenemodel.Material
	lit      math3d.Vec4
	emissive vec
}

// glows reports whether the material lights itself: an exported emissive screen or lamp face, or a sign shadeCast made unlit.
func (p roomPaint) glows() bool { return p.m.Unlit || p.emissive != (vec{}) }

const (
	// An empty room's lamp is off. The point lamp alone barely changes a room under the ambient light and the office sun, so the room's own surfaces darken too: lit surfaces to emptyShade, and the self-lit screens and signs further, to emptyGlow, so they read as switched off.
	emptyShade = .67
	emptyGlow  = .2
	// officeAmbient replaces the campus ambient indoors; the warm tone comes from office_fill.
	officeAmbient = .5
	// officeExposure brightens the office a little ahead of the neutral tone mapping.
	officeExposure = 1.1
	// officeBackground is the clear colour around the floor; the office draws no sky.
	officeBackground = 0x1a2236
	statsEvery       = 2 * time.Second
)

type staffActor struct {
	body, shade *scene3d.Node
	rig         *rig
	posedGen    int64
	lastSlot    staffSlot
}

// staffModels indexes stored looks and the scene's staff_<model>_<n> instances.
var staffModels = [...]string{"mira", "ken", "luna", "scout", "pilot", "maker"}

const (
	// staffPerModel is the number of instances per model in office.scene.yaml.
	staffPerModel = 11
	// staffShades is the first blob shadow of the staff pool; shade0..4 belong to the cast.
	staffShades = 5
)

const (
	// officeSamples is the office stage's MSAA sample count. The stage's gpu.View and its renderer must agree on it, because NSGo skips every draw whose pipeline's sample count differs from the pass's.
	officeSamples = 4
	// officeShadowResolution sizes the office sun's cascades: the 4 cm desk legs and monitor stands still cast a shadow from the far zoom.
	officeShadowResolution = 4096
)

// sampleCount is the MSAA sample count of this stage's view and renderer. Campus stays single-sampled so its look does not change, and the office drops to one sample on a device without 4x MSAA.
func (w *world) sampleCount() int {
	if w.office && !w.singleSample {
		return officeSamples
	}
	return 1
}

// rendererOptions are the renderer settings for this stage, chosen once in setup because w.office is fixed when the stage is created.
func (w *world) rendererOptions() scenemodel.RendererOptions {
	if !w.office {
		return scenemodel.RendererOptions{}
	}
	officeShadows(w.built)
	officeEnvironment(w.built)
	return scenemodel.RendererOptions{ShadowResolution: officeShadowResolution, SampleCount: w.sampleCount()}
}

// officeEnvironment gives the office stage its own tone mapping and ambient occlusion. Campus and office build from the same scene document, so these are set on the office stage's Built rather than in the document's environment, which would change campus too. The renderer reads both every frame; the occlusion only runs because render calls RecordDepthPrepass.
func officeEnvironment(b *scenemodel.Built) {
	env := &b.Environment
	// Neutral keeps the pastel hues while rolling the lit highlights off; agx washes the palette out.
	env.ToneMap.Operator = render3d.ToneMapNeutral
	env.ToneMap.Exposure = officeExposure
	ao := render3d.DefaultSSAOConfig()
	ao.Radius, ao.Intensity, ao.SampleCount = .35, 2, 16
	env.SSAO, env.HasSSAO = ao, true
}

// officeShadows stops the campus sun casting on the office stage. The renderer sizes its directional shadow map from the first shadow-casting directional light in document order, and the campus sun comes first, so without this office_sun's cascades would be ignored. The campus stage builds its own scene and keeps its sun's shadows.
func officeShadows(b *scenemodel.Built) {
	for _, l := range b.Lights {
		if l.Object == "sunlight" {
			l.Doc.Shadows = false
		}
	}
}

// setupOffice prepares the office scene after the renderer is created.
func (w *world) setupOffice() {
	s := w.officeNodes()
	s.stats = os.Getenv("KAJI_STUDIO_STATS") == "1"
}

// officeNodes finds the office and campus nodes once.
func (w *world) officeNodes() *officeScene {
	if w.scn != nil {
		return w.scn
	}
	nodes := w.built.Objects
	s := &officeScene{lamps: map[string]*scene3d.Node{}, paint: map[string][]roomPaint{}, dark: map[string]bool{}, ambient: w.built.Environment.Ambient.Intensity}
	s.displays = map[string][]*scenemodel.Material{}
	var rigidRooms []string
	for _, d := range w.built.Drawables {
		// Rigid leaf geometry has stable local bounds. Keep visibility under the control of sceneMode.
		if d.Skin == nil && d.Node.Enabled && len(d.Node.Children()) == 0 && !d.Node.LocalBounds.Empty() && (strings.HasPrefix(d.Node.Name, "detail_") || strings.HasPrefix(d.Object, "prop_") || strings.HasPrefix(d.Object, "room_")) {
			s.rigid = append(s.rigid, d.Node)
			rm, _ := officeRoom(d.Object)
			rigidRooms = append(rigidRooms, rm)
		}
		if id, ok := officeRoom(d.Object); ok && id != "floor" {
			for i := range d.Parts {
				m := &d.Parts[i].Material
				if tex := m.BaseColorTexture; tex != nil && strings.HasPrefix(d.Node.Name, "detail_") && strings.HasPrefix(tex.Name, "studio-") && !strings.HasPrefix(tex.Name, "studio-print-") {
					s.displays[id] = append(s.displays[id], m)
				}
				s.paint[id] = append(s.paint[id], roomPaint{m: m, lit: m.BaseColor, emissive: m.Emissive})
			}
		}
	}
	if m := nodes["room_meeting"]; m != nil {
		s.booth = [2]*scene3d.Node{m.FindByName("detail_boothA"), m.FindByName("detail_boothB")}
	}
	for id, n := range nodes {
		if !strings.HasPrefix(id, "prop_") {
			continue
		}
		room, ok := officeRoom(id)
		if !ok {
			continue
		}
		r, found := w.storey().room(room)
		if !found || r.Stations >= len(r.Seats) || n.FindByName("chair") == nil {
			continue
		}
		slot := -1
		for i, seat := range r.Seats {
			if absf(seat.Pos[0]-n.Local.Pos.X) < .02 && absf(seat.Pos[1]-n.Local.Pos.Z) < .02 {
				slot = i
				break
			}
		}
		if slot < 0 {
			n.SetVisible(false)
		} else if slot >= r.Stations {
			s.reserve = append(s.reserve, reserveChair{r.ID, slot, n})
		}
	}
	s.walls = cutWalls(w.built)
	wallNodes := make(map[*scene3d.Node]*cutWall, len(s.walls))
	for i := range s.walls {
		wallNodes[s.walls[i].node] = &s.walls[i]
	}
	floor := nodes["office_floor"]
	bank := floor.FindByName("liftBank")
	s.liftBounds = bank.HierarchyBounds()
	for i := range s.liftLeaves {
		prefix := fmt.Sprintf("lift%d", i)
		s.liftLeaves[i] = [2]*scene3d.Node{floor.FindByName(prefix + "Left"), floor.FindByName(prefix + "Right")}
		s.liftDigits[i] = [2]*scene3d.Node{floor.FindByName(prefix + "Floor1"), floor.FindByName(prefix + "Floor2")}
	}
	s.terraceLeaves = [2]*scene3d.Node{floor.FindByName("terraceLeft"), floor.FindByName("terraceRight")}
	for i, id := range []string{"atriumCafe", "atriumLibrary", "atriumGallery"} {
		s.furniture[i] = floor.FindByName(id)
	}
	for i, id := range []string{"prop_floor_3", "prop_floor_4"} {
		s.plants[i] = nodes[id]
	}
	s.office = append(s.office, nodes["office_sun"], nodes["office_fill"], nodes["office_floor"])
	for _, r := range layout.Rooms {
		s.office = append(s.office, nodes["room_"+r.ID])
		lamp := nodes["lamp_"+r.ID]
		s.lamps[r.ID] = lamp
		s.lampList = append(s.lampList, roomLamp{room: r.ID, node: lamp})
	}

	s.strips = map[string]*[4][]roomPaint{}
	s.stripActive = map[string]*uint8{}
	floorPlan := w.storey()
	officeParts(w.built, func(d *scenemodel.Drawable, i int, name string) {
		mat := &d.Parts[i].Material
		room, hasRoom := officeRoom(d.Object)
		if tex := mat.BaseColorTexture; tex != nil && strings.HasPrefix(tex.Name, "studio-") && !strings.HasPrefix(tex.Name, "studio-print-") {
			s.displays[room] = append(s.displays[room], mat)
		}
		if hasRoom && name == "screen" {
			if r, found := floorPlan.room(room); found && r.Kind == "desk" {
				at := d.Node.WorldMatrix().TransformPoint(vec{})
				if at.Y <= stripTop {
					seat, best := -1, float32(math.MaxFloat32)
					for n, st := range r.Seats {
						if dist := (vec{X: at.X - r.Center[0] - st.Pos[0], Z: at.Z - r.Center[1] - st.Pos[1]}).Len(); dist < best {
							seat, best = n, dist
						}
					}
					if seat >= 0 {
						if s.strips[room] == nil {
							s.strips[room] = &[4][]roomPaint{}
							s.stripActive[room] = new(uint8)
						}
						s.strips[room][seat] = append(s.strips[room][seat], roomPaint{m: mat, lit: mat.BaseColor, emissive: mat.Emissive})
					}
				}
			}
		}
		for node := d.Node; node != nil; node = node.Parent() {
			if wall := wallNodes[node]; wall != nil {
				m := &d.Parts[i].Material
				wall.surfaces = append(wall.surfaces, wallSurface{m: m, node: d.Node, alpha: m.BaseColor.W, mode: m.AlphaMode, bounds: d.Node.WorldBounds()})
				break
			}
		}
		if d.Object == "office_floor" {
			for node := d.Node; node != nil; node = node.Parent() {
				if node == bank {
					s.liftSurfaces = append(s.liftSurfaces, &d.Parts[i].Material)
					break
				}
			}
		}
		if d.Object == "office_floor" && (name == "bark" || name == "brass" || name == "vellum" || name == "mint" || name == "tile" || name == "pine") {
			m := &d.Parts[i].Material
			s.wood = append(s.wood, roomPaint{m: m, lit: m.BaseColor})
		}
	})
	for _, d := range w.built.Drawables {
		if strings.HasPrefix(d.Node.Name, "detail_eave") {
			m := &d.Parts[0].Material
			s.walls = append(s.walls, cutWall{node: d.Node, facade: true, height: ceilingY, surfaces: []wallSurface{{m: m, node: d.Node, alpha: m.BaseColor.W, mode: m.AlphaMode, bounds: d.Node.WorldBounds()}}})
		}
	}
	s.displayList = make([]roomDisplayGroup, 0, len(s.displays))
	for room, panels := range s.displays {
		group := roomDisplayGroup{room: room, panels: make([]displayPanel, len(panels))}
		for i, mat := range panels {
			texName := mat.BaseColorTexture.Name
			group.panels[i] = displayPanel{
				mat:      mat,
				kind:     strings.TrimPrefix(texName, "studio-"),
				isDevice: texName == "studio-device",
				isBuild:  texName == "studio-build",
			}
		}
		s.displayList = append(s.displayList, group)
	}
	for i := range s.walls {
		w := &s.walls[i]
		for j, sf := range w.surfaces {
			if j == 0 {
				w.bounds = sf.bounds
			} else {
				w.bounds = w.bounds.Union(sf.bounds)
			}
		}
	}
	margin := vec{X: 2, Y: 2, Z: 2}
	// Group static rigid drawables by room so cullOffice can accept or reject whole rooms in one frustum test.
	type groupedRigid struct {
		node  *scene3d.Node
		entry rigidCullEntry
	}
	byRoom := make(map[string][]groupedRigid, 16)
	var roomOrder []string
	var dynItems []groupedRigid
	for i, n := range s.rigid {
		dyn := n == s.booth[0] || n == s.booth[1]
		box := n.LocalBounds.Transform(n.WorldMatrix())
		box.Min = box.Min.Sub(margin)
		box.Max = box.Max.Add(margin)
		lod, _ := n.UserData.(*furnitureDistance)
		item := groupedRigid{node: n, entry: rigidCullEntry{box: box, center: box.Center(), lod: lod, dynamic: dyn}}
		if dyn {
			dynItems = append(dynItems, item)
			continue
		}
		rm := rigidRooms[i]
		if _, seen := byRoom[rm]; !seen {
			roomOrder = append(roomOrder, rm)
		}
		byRoom[rm] = append(byRoom[rm], item)
	}
	s.rigid = s.rigid[:0]
	s.rigidCull = make([]rigidCullEntry, 0, len(rigidRooms))
	s.rigidGroups = make([]rigidCullGroup, 0, len(roomOrder))
	for _, rm := range roomOrder {
		items := byRoom[rm]
		start := len(s.rigid)
		box := items[0].entry.box
		for _, it := range items {
			s.rigid = append(s.rigid, it.node)
			s.rigidCull = append(s.rigidCull, it.entry)
			box = box.Union(it.entry.box)
		}
		s.rigidGroups = append(s.rigidGroups, rigidCullGroup{box: box, start: start, end: len(s.rigid)})
	}
	for _, it := range dynItems {
		idx := len(s.rigid)
		s.rigid = append(s.rigid, it.node)
		s.rigidCull = append(s.rigidCull, it.entry)
		s.rigidDynamic = append(s.rigidDynamic, idx)
	}
	s.star = nodes["star"]
	s.spirit = nodes["spirit"]
	if s.spirit != nil {
		s.wingL = s.spirit.FindByName("wingL")
		s.wingR = s.spirit.FindByName("wingR")
	}
	s.hall = nodes["hall"]
	s.garden = nodes["garden"]
	s.bay = nodes["bay"]
	s.officeCeiling = nodes["office_ceiling"]
	s.horizon = nodes["horizon"]
	s.sunlight = nodes["sunlight"]
	s.bounce = nodes["bounce"]
	for i := range s.shades {
		s.shades[i] = nodes[fmt.Sprint("shade", i)]
	}
	if ceo := nodes["ceo"]; ceo != nil {
		s.ceoNode = ceo
		s.ceoRig = newRig(ceo)
	}
	for k, m := range staffModels {
		if n := nodes[castModels[m]]; n != nil {
			s.castNodes[k] = n
			s.castRigs[k] = newRig(n)
		}
	}
	for _, id := range []string{"horizon", "bay", "garden", "hall", "sunlight", "bounce"} {
		s.campus = append(s.campus, nodes[id])
	}
	s.leaderRooms = make([]leaderRoomNode, 0, len(leaders))
	for room := range leaders {
		n := nodes[room]
		s.campus = append(s.campus, n)
		s.leaderRooms = append(s.leaderRooms, leaderRoomNode{id: room, node: n})
	}
	for i := range 24 {
		n := nodes[fmt.Sprint("petal", i)]
		s.petals[i] = n
		s.campus = append(s.campus, n)
	}
	for k, m := range staffModels {
		for n := range staffLimit {
			body := nodes[staffID(m, n)]
			if body == nil {
				break
			}
			s.staff[k] = append(s.staff[k], staffActor{body: body, shade: nodes[staffShadeID(k, n)], rig: newRig(body)})
		}
	}
	w.scn = s
	return s
}

// The scene has eleven copies per face. Grow only the exhausted pools, in blocks, so walking between rooms or opening a dialogue does not rebuild the renderer.
type staffCapacity [len(staffModels)]int

func (capacity staffCapacity) grow(f Floor) staffCapacity {
	if !f.Office || f.Crews == nil {
		return capacity
	}
	var count staffCapacity
	for _, crew := range officeCrews(f, &[13]Crew{}) {
		for _, face := range crewModels(crew) {
			if face != "" {
				count[modelIndex(face)]++
			}
		}
	}
	for k, needed := range count {
		if needed > max(capacity[k], staffPerModel) {
			capacity[k] = min(staffLimit, ((needed+11)/12)*12)
		}
	}
	return capacity
}

func staffShadeID(k, n int) string {
	if n < staffPerModel {
		return fmt.Sprint("shade", staffShades+k*staffPerModel+n)
	}
	return fmt.Sprintf("shade_%s_%d", staffModels[k], n)
}

// Extra actors use the same mesh, visibility range and material settings as the authored instances.
func (capacity staffCapacity) expand(doc *sceneformat.SceneDoc) error {
	if capacity == (staffCapacity{}) {
		return nil
	}
	for i := range doc.Layers {
		layer := &doc.Layers[i]
		if layer.Name != "staff" {
			continue
		}
		templates := map[string]sceneformat.ObjectDoc{}
		for _, obj := range layer.Objects {
			templates[obj.ID] = obj
		}
		for k, size := range capacity {
			if size <= staffPerModel {
				continue
			}
			actor, ok := templates[staffID(staffModels[k], 0)]
			shadow, hasShadow := templates[staffShadeID(k, 0)]
			if !ok || !hasShadow {
				return fmt.Errorf("missing office staff template for %s", staffModels[k])
			}
			for n := staffPerModel; n < size; n++ {
				actor.ID, shadow.ID = staffID(staffModels[k], n), staffShadeID(k, n)
				layer.Objects = append(layer.Objects, actor, shadow)
			}
		}
		return nil
	}
	return fmt.Errorf("missing office staff layer")
}

// staffID is the scene object of the n-th instance of a staff model.
func staffID(model string, n int) string { return fmt.Sprintf("staff_%s_%d", model, n) }

// Only the interior slab cuts away. The structural roof edge and lift cap belong to the facade.
func (w *world) showCeiling(eyeY float32) {
	if s := w.scn; s != nil && s.officeCeiling != nil {
		s.officeCeiling.SetVisible(w.office && !w.controlRoom && (w.roofView || eyeY < ceilingY))
		return
	}
	w.built.Objects["office_ceiling"].SetVisible(w.office && !w.controlRoom && (w.roofView || eyeY < ceilingY))
}

// sceneMode switches between the office and campus object sets each frame, after pose.
func (w *world) sceneMode(f Floor) {
	s := w.officeNodes()
	if w.office && !f.FirstPerson {
		w.showCeiling(w.officeEyeY(1.5))
	} else {
		w.showCeiling(0)
	}
	for _, n := range s.office {
		n.SetVisible(w.office)
	}
	if !w.office {
		// Campus districts keep exactly the state pose leaves them in; only the always-on backdrop and lights are restored.
		s.horizon.SetVisible(true)
		s.sunlight.SetVisible(true)
		s.bounce.SetVisible(true)
		for _, pool := range s.staff {
			for i := range pool {
				pool[i].body.SetVisible(false)
				pool[i].shade.SetVisible(false)
			}
		}
		w.built.Environment.Ambient.Intensity = s.ambient
		return
	}
	for _, n := range s.campus {
		n.SetVisible(false)
	}
	for _, l := range s.lampList {
		lit := l.room == f.Room || lampLit(l.room, f.Crews)
		l.node.SetVisible(lit)
		s.shadeRoom(l.room, !lit)
	}
	w.built.Environment.Ambient.Intensity = officeAmbient
	if f.Evening {
		w.built.Environment.Ambient.Intensity *= .62
	}
	for i, node := range s.furniture {
		if node != nil {
			node.SetVisible(i == f.Furniture)
		}
	}
	for _, node := range s.plants {
		if node != nil {
			node.SetVisible(!f.HidePlants)
		}
	}
	if s.evening != f.Evening || s.upper != f.Upper || s.finish != f.Finish {
		s.finish = f.Finish
		s.evening, s.upper = f.Evening, f.Upper
		for _, p := range s.wood {
			color := p.lit
			switch f.Finish {
			case 1:
				color.X *= .48
				color.Y *= .63
				color.Z *= .82
			case 2:
				color.X *= .54
				color.Y = min(1, color.Y*1.18)
				color.Z = min(1, color.Z*1.22)
			}
			if f.Upper {
				color.X, color.Y, color.Z = color.Z, color.X, color.Y
			}
			if f.Evening {
				color.X *= .44
				color.Y *= .56
				color.Z = min(1, color.Z*1.35)
			}
			p.m.BaseColor = color
		}
	}
	accepted := 0
	if f.Company {
		accepted = len(f.Accepted) + 1
	}
	for _, done := range f.approvals() {
		if done {
			accepted++
		}
	}
	crews := officeCrews(f, &s.crewScratch)
	var opsCrew *Crew
	for i := range crews {
		if crews[i].Room == "ops" {
			opsCrew = &crews[i]
			break
		}
	}
	var zeroCrew Crew
	for gi := range s.displayList {
		group := &s.displayList[gi]
		crew := &zeroCrew
		for i := range crews {
			if crews[i].Room == group.room {
				crew = &crews[i]
				break
			}
		}
		for i, dp := range group.panels {
			source := crew
			if dp.isBuild {
				if opsCrew != nil {
					source = opsCrew
				} else {
					source = &zeroCrew
				}
			}
			row := displayRowKind(dp.kind, *source, accepted)
			elapsed := w.elapsed
			if dp.isDevice {
				elapsed += float32(i) * .8
			}
			setDisplayFrameKind(dp.mat, dp.kind, row, elapsed)
		}
	}
	s.pulseStrips(crews, w.elapsed)
	for i, leaves := range s.liftLeaves {
		s.liftDigits[i][0].SetVisible(!f.Upper)
		s.liftDigits[i][1].SetVisible(f.Upper && f.Level < 2)
		delta := max(0, w.elapsed-s.doorAt) / doorTime
		switch {
		case f.Lift != i+1:
			s.liftOpen[i] = max(0, s.liftOpen[i]-delta)
		case w.ride.car == i+1 && w.ride.trip > 0:
			// Derive both leaves from the ride clock even if a frame was skipped.
			s.liftOpen[i] = min(1, max(0, 1-w.ride.trip/doorTime, (w.ride.trip-liftOpenAt)/doorTime))
		default:
			s.liftOpen[i] = min(1, s.liftOpen[i]+delta)
		}
		travel := .56 * smooth(s.liftOpen[i])
		if posL := (vec{X: -travel}); leaves[0].Local.Pos != posL {
			leaves[0].SetPosition(posL)
		}
		if posR := (vec{X: travel}); leaves[1].Local.Pos != posR {
			leaves[1].SetPosition(posR)
		}
	}
	if len(s.reserve) > 0 {
		floorPlan := w.storey()
		hires := f.ActiveHires()
		for _, chair := range s.reserve {
			r, _ := floorPlan.room(chair.room)
			occupied := false
			for i := range crews {
				if crews[i].Room == chair.room {
					occupied = crews[i].Names[chair.slot] != ""
					break
				}
			}
			chair.node.SetVisible(chair.slot < r.seatsFor(hires) && occupied)
		}
	}
	if s.booth[0] != nil {
		r, _ := w.storey().room("meeting")
		p := r.local(w.player)
		open := smooth(math3d.Clamp((1.8-absf(p.Z-.28))/.95, 0, 1))
		if p.X < 2.2 || p.X > 4.3 {
			open = 0
		}
		for i, n := range s.booth {
			if pos := (vec{X: float32(2-i) * .54 * open}); n.Local.Pos != pos {
				n.SetPosition(pos)
			}
		}
	}
	s.slideTerraceDoor(w.player)
	s.doorAt = w.elapsed
}

// Preserve each material's original opacity, including tinted glazing.
type wallSurface struct {
	m      *scenemodel.Material
	node   *scene3d.Node
	alpha  float32
	mode   render3d.AlphaMode
	bounds math3d.AABB
}

type cutWall struct {
	node     *scene3d.Node
	normal   [2]float32
	height   float32
	decor    bool
	facade   bool
	bounds   math3d.AABB
	anyFaded bool
	surfaces []wallSurface
}

// cutName matches build.py's wall group names: {wall,facade,decor}.<side>.<height cm>.<n>.
var cutName = regexp.MustCompile(`^(wall|decor|facade)\.([nsew])\.(\d+)\.\d+$`)

// sideNormal is the outward normal of a wall side on the floor plan: north is -Z.
var sideNormal = map[string][2]float32{"n": {0, -1}, "s": {0, 1}, "w": {-1, 0}, "e": {1, 0}}

// cutWalls finds the wall groups of the office floor and room models.
func cutWalls(scene *scenemodel.Built) []cutWall {
	var walls []cutWall
	for obj, model := range scene.Models {
		if obj != "office_floor" && !strings.HasPrefix(obj, "room_") {
			continue
		}
		for gi, node := range model.Nodes {
			if node == nil || gi >= len(model.Doc.Nodes) {
				continue
			}
			m := cutName.FindStringSubmatch(model.Doc.Nodes[gi].Name)
			if m == nil {
				continue
			}
			cm, _ := strconv.Atoi(m[3])
			walls = append(walls, cutWall{node: node, facade: m[1] == "facade", normal: sideNormal[m[2]], height: float32(cm) / 100, decor: m[1] == "decor"})
		}
	}
	return walls
}

func (surface wallSurface) blocksPlayer(ray math3d.Ray) bool {
	bounds := surface.bounds
	entry, exit, hit := ray.IntersectAABB(bounds)
	if !hit || entry >= 1 {
		return false
	}
	if surface.node.Name != "detail_eaveRing" {
		return true
	}
	// The ring's bounding box also covers the open interior. Only its border occludes the player.
	atEdge := func(p vec) bool {
		return absf(p.X) >= bounds.Max.X-eaveDepth-.34 || absf(p.Z) >= bounds.Max.Z-eaveDepth-.34
	}
	return atEdge(ray.At(max(0, entry))) || atEdge(ray.At(min(1, exit)))
}

func aabbOverlap(a, b math3d.AABB) bool {
	return a.Min.X <= b.Max.X && a.Max.X >= b.Min.X &&
		a.Min.Y <= b.Max.Y && a.Max.Y >= b.Min.Y &&
		a.Min.Z <= b.Max.Z && a.Max.Z >= b.Min.Z
}

// Fade only meshes crossing the camera-to-player segment. Never transform the wall or its artwork.
func (s *officeScene) wallSightline(eye, player vec, follow bool) {
	target := player.Add(vec{Y: .85})
	ray := math3d.Ray{Origin: eye, Dir: target.Sub(eye)}
	segBox := math3d.AABB{
		Min: vec{X: min(eye.X, target.X), Y: min(eye.Y, target.Y), Z: min(eye.Z, target.Z)},
		Max: vec{X: max(eye.X, target.X), Y: max(eye.Y, target.Y), Z: max(eye.Z, target.Z)},
	}
	for i := range s.walls {
		wall := &s.walls[i]
		if !follow || !aabbOverlap(segBox, wall.bounds) {
			if !wall.anyFaded {
				continue
			}
			for _, surface := range wall.surfaces {
				surface.m.BaseColor.W, surface.m.AlphaMode = surface.alpha, surface.mode
			}
			wall.anyFaded = false
			continue
		}
		faded := false
		for _, surface := range wall.surfaces {
			alpha, mode := surface.alpha, surface.mode
			if aabbOverlap(segBox, surface.bounds) && surface.blocksPlayer(ray) {
				alpha, mode = alpha*.22, render3d.AlphaBlend
				faded = true
			}
			surface.m.BaseColor.W, surface.m.AlphaMode = alpha, mode
		}
		wall.anyFaded = faded
	}
}

// controlRoomWalls fades camera-facing perimeter facades and tall sightline walls so all 12 rooms remain readable in the tactical overview.
func (s *officeScene) controlRoomWalls(eye, focus vec) {
	target := focus.Add(vec{Y: .6})
	ray := math3d.Ray{Origin: eye, Dir: target.Sub(eye)}
	segBox := math3d.AABB{
		Min: vec{X: min(eye.X, target.X), Y: min(eye.Y, target.Y), Z: min(eye.Z, target.Z)},
		Max: vec{X: max(eye.X, target.X), Y: max(eye.Y, target.Y), Z: max(eye.Z, target.Z)},
	}
	viewDir := vec{X: eye.X - focus.X, Z: eye.Z - focus.Z}
	for i := range s.walls {
		wall := &s.walls[i]
		facing := wall.normal[0]*viewDir.X + wall.normal[1]*viewDir.Z
		fadeWall := wall.facade || (wall.height >= 2.2 && facing > 0)
		if !fadeWall && !aabbOverlap(segBox, wall.bounds) {
			if !wall.anyFaded {
				continue
			}
			for _, surface := range wall.surfaces {
				surface.m.BaseColor.W, surface.m.AlphaMode = surface.alpha, surface.mode
			}
			wall.anyFaded = false
			continue
		}
		faded := false
		for _, surface := range wall.surfaces {
			alpha, mode := surface.alpha, surface.mode
			if fadeWall || (aabbOverlap(segBox, surface.bounds) && surface.blocksPlayer(ray)) {
				alpha, mode = alpha*.24, render3d.AlphaBlend
				faded = true
			}
			surface.m.BaseColor.W, surface.m.AlphaMode = alpha, mode
		}
		wall.anyFaded = faded
	}
}

// Keep the bank rigid. Only the sightline from the camera to the player can make it translucent.
func (s *officeScene) liftSightline(eye, player vec, follow bool) {
	faded := false
	if follow {
		ray := math3d.Ray{Origin: eye, Dir: player.Add(vec{Y: .85}).Sub(eye)}
		if entry, _, hit := ray.IntersectAABB(s.liftBounds); hit && entry < 1 {
			faded = true
		}
	}
	if s.liftInit && s.liftFaded == faded {
		return
	}
	s.liftInit = true
	s.liftFaded = faded
	alpha, mode := float32(1), render3d.AlphaOpaque
	if faded {
		alpha, mode = .18, render3d.AlphaBlend
	}
	for _, surface := range s.liftSurfaces {
		surface.BaseColor.W, surface.AlphaMode = alpha, mode
	}
}

// Open ahead of the threshold from either side, holding both leaves clear while crossing.
func (s *officeScene) slideTerraceDoor(player vec) {
	center := terraceCenter(layout.Terrace.Min[1])
	half := terraceHalfWidth()
	distance := max(absf(player.X-center.X)-half, absf(player.Z-center.Z))
	travel := half * smooth(max(0, min(1, (1.85-distance)/1.30)))
	for i, node := range s.terraceLeaves {
		if pos := (vec{X: float32(2*i-1) * travel}); node.Local.Pos != pos {
			node.SetPosition(pos)
		}
	}
}

// Strip colours for live desk telemetry: mint (working), amber (thinking/attention), coral (error), gold (celebrating).
var (
	stripMint  = vec{X: .3, Y: 1, Z: .25}
	stripAmber = vec{X: 1, Y: .74, Z: .18}
	stripCoral = vec{X: 1, Y: .3, Z: .26}
	stripGold  = vec{X: 1, Y: .88, Z: .35}
)

const stripRest = .3

// stripStyle returns the pulse colour, pulse frequency (Hz), and whether the seat's desk strip should pulse.
func stripStyle(c Crew, n int) (vec, float32, bool) {
	if n < 0 || n >= len(c.Names) || c.Names[n] == "" {
		return vec{}, 0, false
	}
	status := c.SeatStatuses[n]
	if status == "" && c.Phase == "building" && (c.Working[n] || c.Active == n) {
		status = SeatWorking
	}
	switch status {
	case SeatWorking:
		return stripMint, typingGlance, true
	case SeatThinking:
		return stripAmber, typingGlance * .7, true
	case SeatAttention:
		return stripAmber, typingGlance * 1.4, true
	case SeatError:
		return stripCoral, typingGlance * 2.5, true
	case SeatCelebrating:
		return stripGold, typingGlance * 1.6, true
	default:
		return vec{}, 0, false
	}
}

// pulseStrips pulses each active employee's desk strip colour-coded by live state. Idle strips retain the room's lighting.
func (s *officeScene) pulseStrips(crews []Crew, t float32) {
	for ci := range crews {
		c := &crews[ci]
		seats := s.strips[c.Room]
		if seats == nil || s.dark[c.Room] {
			continue
		}
		var activeMask *uint8
		if s.stripActive != nil {
			activeMask = s.stripActive[c.Room]
		}
		for n, strip := range seats {
			if len(strip) == 0 {
				continue
			}
			pulseColor, freq, active := stripStyle(*c, n)
			bit := uint8(1 << n)
			if !active {
				if activeMask == nil || (*activeMask)&bit != 0 {
					for _, p := range strip {
						p.m.BaseColor, p.m.Emissive = p.lit, p.emissive
					}
					if activeMask != nil {
						*activeMask &^= bit
					}
				}
				continue
			}
			if activeMask != nil {
				*activeMask |= bit
			}
			// A near-square blink reads better than a slow fade from 18 m.
			k := math3d.Clamp(.5+1.5*sin(2*math.Pi*freq*t), 0, 1)
			for _, p := range strip {
				rest := p.lit.XYZ().Scale(stripRest)
				col := rest.Add(pulseColor.Sub(rest).Scale(k))
				p.m.BaseColor = math3d.Vec4{X: col.X, Y: col.Y, Z: col.Z, W: p.lit.W}
				p.m.Emissive = col.Scale(.8)
			}
		}
	}
}

// shadeRoom darkens an empty room's surfaces, or restores them once someone sits there again.
func (s *officeScene) shadeRoom(id string, dark bool) {
	if s.dark[id] == dark {
		return
	}
	s.dark[id] = dark
	if s.stripActive != nil {
		if m := s.stripActive[id]; m != nil {
			*m = 0
		}
	}
	for _, p := range s.paint[id] {
		k := float32(1)
		if dark {
			k = emptyShade
			if p.glows() {
				k = emptyGlow
			}
		}
		p.m.BaseColor = math3d.Vec4{X: p.lit.X * k, Y: p.lit.Y * k, Z: p.lit.Z * k, W: p.lit.W}
		p.m.Emissive = p.emissive.Scale(k)
	}
}

// lampLit reports whether a room's lamp is on: reception and the lounge stay lit, other rooms only while someone sits there. Without crew data every lamp is on.
func lampLit(room string, crews *[12]Crew) bool {
	if room == "lobby" || room == "lounge" || crews == nil {
		return true
	}
	for i := range crews {
		c := &crews[i]
		if c.Room != room {
			continue
		}
		for _, name := range c.Names {
			if name != "" {
				return true
			}
		}
		return false
	}
	return true
}

// officeClear is the clear colour that replaces the sky, and whether it applies.
func (w *world) officeClear() (uint32, bool) { return officeBackground, w.office }

// logStats reports render statistics for the frame just prepared.
func (w *world) logStats(stats render3d.RenderStats) {
	s := w.scn
	if s == nil || !s.stats || time.Since(s.reported) < statsEvery {
		return
	}
	s.reported = time.Now()
	cpu := 0.0
	if s.frames > 0 {
		cpu = float64(s.cpu.Microseconds()) / 1000 / float64(s.frames)
	}
	fmt.Printf("Skyport stats: office=%v zoom=%.2f draws=%d opaque=%d transparent=%d batches=%d items=%d visible=%d culled=%d occluded=%d triangles=%d materials=%d pipelines=%d gpu=%.2fms cpu=%.2fms cpupeak=%.2fms frames=%d\n",
		w.office, w.zoomDistance(), stats.TotalDrawCalls, stats.OpaqueDraws, stats.TransparentDraws, stats.InstancedBatches, stats.TotalItems, stats.VisibleItems, stats.CulledItems, stats.Occluded, stats.Triangles, stats.MaterialSwitches, stats.PipelineSwitches, stats.GPUMs, cpu, float64(s.cpuPeak.Microseconds())/1000, s.frames)
	s.cpu, s.cpuPeak, s.frames = 0, 0, 0
}

// timeFrame adds the CPU time of the frame render started at start to the next stats report.
func (w *world) timeFrame(start time.Time) {
	s := w.scn
	if s == nil || !s.stats {
		return
	}
	d := time.Since(start)
	s.cpu += d
	s.cpuPeak = max(s.cpuPeak, d)
	s.frames++
}

// castLook is the cel look shared by the cast and the staff pool: the toon ramp and the factor every cel-shaded base colour is multiplied by, a skinned character's textured one included.
type castLook struct {
	toon  scenemodel.ToonShading
	shade float32
}

var (
	// campusCast keeps the hard three-band look with every colour darkened.
	campusCast = castLook{toon: scenemodel.ToonShading{Bands: 3, Smoothness: .04, Rim: .065, ShadowColor: vec{X: .16, Y: .13, Z: .24}}, shade: .72}
	// officeCast grades the bands into each other so the smooth-shaded faces, hair and capes read as gradients, and leaves the colours as painted: only the dark band and cast shadows dim, to their ShadowColor share of the light.
	officeCast = castLook{toon: scenemodel.ToonShading{Bands: 3, Smoothness: .18, Rim: .12, ShadowColor: vec{X: .16, Y: .13, Z: .24}}, shade: 1}
)

// look is this stage's cel look, chosen once in setup like rendererOptions.
func (w *world) look() castLook {
	if w.office {
		return officeCast
	}
	return campusCast
}

// Painted surfaces carry their own lighting. The remaining meshes share the sun and its moving shadow bands. The staff pool draws like the cast without outlines, and the office's screens, lamps and door signs glow.
func shadeCast(scene *scenemodel.Built, look castLook) {
	glow := glowingParts(scene)
	for _, drawable := range scene.Drawables {
		staff := strings.HasPrefix(drawable.Object, "staff_")
		switch drawable.Object {
		case "ceo", "mira", "ken", "luna", "hire1", "hire2", "hire3", "horizon", "garden", "prop_lobby_ken", "prop_lobby_luna":
		default:
			if !staff {
				for _, i := range glow[drawable] {
					m := &drawable.Parts[i].Material
					if m.Emissive != (vec{}) {
						// The exported material already glows under the lights.
						continue
					}
					m.Unlit = true
					m.BaseColor.X = min(1, m.BaseColor.X*1.12)
					m.BaseColor.Y = min(1, m.BaseColor.Y*1.12)
					m.BaseColor.Z = min(1, m.BaseColor.Z*1.12)
				}
				continue
			}
		}
		for i := range drawable.Parts {
			m := &drawable.Parts[i].Material
			if drawable.Object == "garden" {
				if m.BaseColorTexture != nil {
					m.AlphaMode, m.AlphaCutoff = render3d.AlphaMask, .44
					m.DoubleSided, m.Unlit = true, true
				}
				continue
			}
			if m.BaseColorTexture != nil && (drawable.Skin == nil || m.Unlit) {
				// A rigid character's painted face and silk sash carry their own shading. A skinned character (rig.py) paints its whole body in one texture, so it is cel shaded and outlined like the flat colours, its base colour tinting the texture; only its face, which rig.py exports unlit, stays as painted.
				m.Unlit = true
				continue
			}
			m.BaseColor.X *= look.shade
			m.BaseColor.Y *= look.shade
			m.BaseColor.Z *= look.shade
			m.Shading = scenemodel.MaterialToon
			m.Toon = look.toon
			if staff || look == officeCast && drawable.Skin != nil {
				// Avoid rebuilding outline normals on every animated office mesh each frame.
				m.OutlineWidth = 0
				continue
			}
			m.OutlineColor = math3d.Vec4{X: .015, Y: .01, Z: .036, W: .82}
			m.OutlineWidth, m.OutlineScreen = 1.05, true
		}
	}
}

// glowingParts finds the parts of the office models whose glTF material is a screen, a lamp face or a door sign (screen, lamp, sign_<accent>).
func glowingParts(scene *scenemodel.Built) map[*scenemodel.Drawable][]int {
	glow := map[*scenemodel.Drawable][]int{}
	officeParts(scene, func(d *scenemodel.Drawable, part int, material string) {
		if glowing(material) {
			glow[d] = append(glow[d], part)
		}
	})
	return glow
}

// officeParts visits every triangle part of the office models (the floor, the rooms and the generated props placed in them) with its glTF material name. Build does not keep material names on parts, so each drawable is traced back to its glTF node, whose triangle primitives become its parts in order.
func officeParts(scene *scenemodel.Built, visit func(d *scenemodel.Drawable, part int, material string)) {
	byNode := map[*scene3d.Node]*scenemodel.Drawable{}
	for _, d := range scene.Drawables {
		if _, ok := officeRoom(d.Object); ok {
			byNode[d.Node] = d
		}
	}
	for obj, model := range scene.Models {
		if _, ok := officeRoom(obj); !ok {
			continue
		}
		for gi, node := range model.Nodes {
			d := byNode[node]
			if d == nil || gi >= len(model.Doc.Nodes) {
				continue
			}
			mi := model.Doc.Nodes[gi].Mesh
			if mi < 0 || mi >= len(model.Doc.Meshes) {
				continue
			}
			part := 0
			for _, prim := range model.Doc.Meshes[mi].Primitives {
				if prim.Mode != gltf.ModeTriangles && prim.Mode != gltf.ModeTriangleStrip && prim.Mode != gltf.ModeTriangleFan {
					continue
				}
				if part < len(d.Parts) && prim.Material >= 0 && prim.Material < len(model.Doc.Materials) {
					visit(d, part, strings.TrimSuffix(model.Doc.Materials[prim.Material].Name, ".material.yaml"))
				}
				part++
			}
		}
	}
}

// stripTop separates the keyboard light (0.73 m) and monitor strips (0.81 m) from screen centres (at least 0.94 m). The prop packer preserves each strip as a separate mesh.
const stripTop = .9

// statusStrips groups the screen-coloured activity lights by room and seat.
func statusStrips(scene *scenemodel.Built, floor *officeLayout) map[string]*[4][]*scenemodel.Material {
	strips := map[string]*[4][]*scenemodel.Material{}
	officeParts(scene, func(d *scenemodel.Drawable, part int, material string) {
		id, ok := officeRoom(d.Object)
		r, found := floor.room(id)
		if !ok || !found || r.Kind != "desk" || material != "screen" {
			return
		}
		at := d.Node.WorldMatrix().TransformPoint(vec{})
		if at.Y > stripTop {
			return
		}
		seat, best := -1, float32(math.MaxFloat32)
		// Match each strip to the nearest chair across all desk orientations.
		for n, st := range r.Seats {
			if d := (vec{X: at.X - r.Center[0] - st.Pos[0], Z: at.Z - r.Center[1] - st.Pos[1]}).Len(); d < best {
				seat, best = n, d
			}
		}
		if strips[id] == nil {
			strips[id] = &[4][]*scenemodel.Material{}
		}
		strips[id][seat] = append(strips[id][seat], &d.Parts[part].Material)
	})
	return strips
}

// officeRoom reports which part of the office floor a scene object draws: the room id for room_<id> and for the generated props placed in it (prop_<id>_<n>, children of the room's object written by kaji-assets/studio/models/build.py), and floor for office_floor and its props.
func officeRoom(object string) (string, bool) {
	if object == "office_floor" {
		return "floor", true
	}
	if id, ok := strings.CutPrefix(object, "room_"); ok {
		return id, true
	}
	if rest, ok := strings.CutPrefix(object, "prop_"); ok {
		if i := strings.LastIndexByte(rest, '_'); i > 0 {
			return rest[:i], true
		}
	}
	return "", false
}

// glowing reports whether a material name, as kiln exports it ("screen.material.yaml") or bare ("screen"), is one the office lights itself.
func glowing(name string) bool {
	name = strings.TrimSuffix(name, ".material.yaml")
	return name == "screen" || name == "lamp" || strings.HasPrefix(name, "sign_")
}
