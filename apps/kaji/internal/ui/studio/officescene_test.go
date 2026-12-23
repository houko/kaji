package studio

import (
	"fmt"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func officeSceneFixture(t *testing.T) (*sceneformat.SceneDoc, *scenemodel.Built) {
	t.Helper()
	data, err := assets.ReadFile("office.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
	if err != nil {
		t.Fatal(err)
	}
	shadeCast(scene, campusCast)
	return doc, scene
}

func TestAtriumExhibits(t *testing.T) {
	doc, original := officeSceneFixture(t)
	installAtriumExhibits(doc, "")
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"prop_lobby_0", "prop_lobby_1", "prop_lobby_2"} {
		if original.Objects[id] == nil || scene.Objects[id] != nil {
			t.Fatal(id)
		}
	}
	if err := fitStorey(scene, &research, ""); err != nil {
		t.Fatal(err)
	}
	w := officeWorld("lobby")
	w.upper, w.built = true, scene
	f := Floor{Room: "lobby", Office: true, Upper: true, FirstPerson: true}
	w.step(.016, f, func(int) {})
	w.pose(f)
	w.sceneMode(f)
	r, _ := w.officeRoom()
	for _, hero := range []string{"ken", "luna"} {
		n := scene.Objects["prop_lobby_"+hero]
		if n == nil || !n.EffectiveVisible() {
			t.Fatal(hero)
		}
		eye := r.world(vec{Y: 1.6, Z: 1.55})
		center := r.world(n.Local.Pos).Add(vec{Y: .7})
		w.objectView = nil
		if !w.useObject(math3d.Ray{Origin: eye, Dir: center.Sub(eye).Norm()}, f) || w.objectView == nil || w.objectView.center.Sub(center).Len() > .1 {
			t.Errorf("cannot inspect %s", hero)
		}
	}
}

// officeObject reports whether a scene object belongs to the office floor and must stay hidden on campus.
func officeObject(id string) bool {
	for _, prefix := range []string{"office_", "room_", "prop_", "lamp_", "wall_", "staff_"} {
		if strings.HasPrefix(id, prefix) {
			return true
		}
	}
	var n int
	if _, err := fmt.Sscanf(id, "shade%d", &n); err == nil && n >= staffShades {
		return true
	}
	return false
}

func visibility(scene *scenemodel.Built) map[string]bool {
	seen := map[string]bool{}
	for id, n := range scene.Objects {
		seen[id] = n.EffectiveVisible()
	}
	return seen
}

func light(scene *scenemodel.Built, id string) *scenemodel.Light {
	for _, l := range scene.Lights {
		if l.Object == id {
			return l
		}
	}
	return nil
}

func TestOfficeSceneCampus(t *testing.T) {
	_, scene := officeSceneFixture(t)
	w := world{built: scene, keys: input.NewActions()}
	env := scene.Environment
	if opts := w.rendererOptions(); opts != (scenemodel.RendererOptions{Retained: true}) || w.sampleCount() != 1 {
		t.Fatalf("campus renderer options changed: %+v, %d samples", opts, w.sampleCount())
	}
	if scene.Environment.ToneMap != env.ToneMap || scene.Environment.ToneMap.Operator != render3d.ToneMapNone || scene.Environment.HasSSAO {
		t.Fatalf("campus environment changed: tone map %+v, ssao %v", scene.Environment.ToneMap, scene.Environment.HasSSAO)
	}
	sun := light(scene, "sunlight")
	if sun == nil || !sun.Doc.Shadows || sun.Doc.EffectiveIntensity() != 1.48 || sun.Doc.Shadow.MaxDistance != 16 || sun.Doc.Shadow.Softness != 1.1 || sun.Doc.Shadow.Opacity != .68 || sun.Doc.Shadow.Cascades != 0 {
		t.Fatalf("campus sun changed: %+v", sun)
	}
	if bounce := light(scene, "bounce"); bounce == nil || bounce.Doc.Shadows || bounce.Doc.EffectiveIntensity() != .78 {
		t.Fatalf("campus bounce changed: %+v", bounce)
	}
	// The campus sun must stay the first shadow-casting directional light, which sizes the shared shadow map.
	for _, l := range scene.Lights {
		if l.Doc.Shadows && l.Doc.Kind == sceneformat.LightDirectional {
			if l.Object != "sunlight" {
				t.Fatalf("%s casts before the campus sun", l.Object)
			}
			break
		}
	}
	ambient := scene.Environment.Ambient.Intensity
	for _, room := range []string{"archive", "plaza", "product"} {
		w.enter(room)
		f := Floor{Room: room, Names: [4]string{"Ken", "one"}}
		w.pose(f)
		before := visibility(scene)
		w.sceneMode(f)
		after := visibility(scene)
		for id, v := range after {
			if v != before[id] {
				t.Errorf("%s: sceneMode changed %s on campus", room, id)
			}
			if v && officeObject(id) {
				t.Errorf("%s: office object %s shows on campus", room, id)
			}
		}
		for _, id := range []string{"sunlight", "bounce", "horizon"} {
			if !after[id] {
				t.Errorf("%s: %s hidden on campus", room, id)
			}
		}
		if scene.Environment.Ambient.Intensity != ambient {
			t.Errorf("%s: campus ambient moved to %v", room, scene.Environment.Ambient.Intensity)
		}
		if _, ok := w.officeClear(); ok {
			t.Errorf("%s: campus must draw the sky", room)
		}
	}
}

func TestOfficeSceneOffice(t *testing.T) {
	_, scene := officeSceneFixture(t)
	w := world{built: scene, keys: input.NewActions(), office: true}
	ambient := scene.Environment.Ambient.Intensity
	opts := w.rendererOptions()
	if opts.ShadowResolution != 4096 || !opts.Retained || opts.SampleCount != 4 || w.sampleCount() != opts.SampleCount {
		t.Fatalf("office renderer options: %+v, view samples %d", opts, w.sampleCount())
	}
	if tm := scene.Environment.ToneMap; tm.Operator != render3d.ToneMapNeutral || tm.Exposure != 1.1 {
		t.Errorf("office tone map: %+v", tm)
	}
	if ao := scene.Environment.SSAO; !scene.Environment.HasSSAO || ao.Radius != .35 || ao.Intensity != 2 || ao.SampleCount != 16 || ao.Validate() != nil {
		t.Errorf("office ssao: %v %+v", scene.Environment.HasSSAO, ao)
	}
	for _, l := range scene.Lights {
		if l.Doc.Shadows && l.Doc.Kind == sceneformat.LightDirectional {
			if l.Object != "office_sun" || l.Doc.Shadow.Cascades != 2 {
				t.Fatalf("office shadows come from %s with %d cascades", l.Object, l.Doc.Shadow.Cascades)
			}
			break
		}
	}
	w.enter("lobby")
	var crews [12]Crew
	for i, r := range layout.Rooms {
		crews[i].Room = r.ID
	}
	crews[1].Names[2] = "Ada" // design has a hire at work
	f := Floor{Room: "lobby", Office: true, Crews: &crews, Names: [4]string{"Mira"}}
	w.pose(f)
	w.sceneMode(f)
	seen := visibility(scene)
	for _, id := range []string{"office_sun", "office_fill", "office_floor"} {
		if !seen[id] {
			t.Errorf("%s hidden in the office", id)
		}
	}
	for _, r := range layout.Rooms {
		if !seen["room_"+r.ID] {
			t.Errorf("room_%s hidden in the office", r.ID)
		}
	}
	hidden := []string{"sunlight", "bounce", "horizon", "bay", "garden", "hall"}
	for room := range leaders {
		hidden = append(hidden, room)
	}
	for i := range 24 {
		hidden = append(hidden, fmt.Sprint("petal", i))
	}
	for _, id := range hidden {
		if seen[id] {
			t.Errorf("%s shows in the office", id)
		}
	}
	for room, lit := range map[string]bool{"product": false, "design": true, "security": false, "meeting": false, "lobby": true, "lounge": true} {
		if seen["lamp_"+room] != lit {
			t.Errorf("lamp_%s lit = %v, want %v", room, seen["lamp_"+room], lit)
		}
	}
	// An empty room darkens its own surfaces, its screens and signs furthest; an occupied one keeps its colours.
	shade := func(room string) (lit, glow float32) {
		lit, glow = -1, -1
		for _, p := range w.scn.paint[room] {
			if p.lit.X == 0 {
				continue
			}
			k := p.m.BaseColor.X / p.lit.X
			if p.glows() {
				glow = k
			} else {
				lit = k
			}
		}
		return lit, glow
	}
	if lit, glow := shade("product"); !officeNear(lit, emptyShade) || !officeNear(glow, emptyGlow) {
		t.Errorf("the empty product room is shaded %.2f, its screens %.2f", lit, glow)
	}
	if lit, glow := shade("design"); lit != 1 || glow != 1 {
		t.Errorf("the occupied design room is shaded %.2f, its screens %.2f", lit, glow)
	}
	if scene.Environment.Ambient.Intensity != officeAmbient || ambient == officeAmbient {
		t.Errorf("office ambient = %v", scene.Environment.Ambient.Intensity)
	}
	if c, ok := w.officeClear(); !ok || c != 0x1a2236 {
		t.Errorf("office clear = %#x %v", c, ok)
	}
	// Without crew data the rooms stay lit.
	f.Crews = nil
	w.sceneMode(f)
	if !scene.Objects["lamp_product"].EffectiveVisible() {
		t.Error("lamps must stay on until crews arrive")
	}
	if lit, glow := shade("product"); lit != 1 || glow != 1 {
		t.Errorf("a room lit again keeps a shade of %.2f, screens %.2f", lit, glow)
	}
}

func TestOfficeSceneLights(t *testing.T) {
	_, scene := officeSceneFixture(t)
	points := 0
	for _, l := range scene.Lights {
		switch {
		case strings.HasPrefix(l.Object, "lamp_"):
			points++
			if l.Doc.Kind != sceneformat.LightPoint || l.Doc.Shadows || l.Doc.Range != 6 || l.Doc.Color != "#ffe2b8" {
				t.Errorf("%s: %+v", l.Object, l.Doc)
			}
		case l.Object == "office_fill":
			if l.Doc.Kind != sceneformat.LightDirectional || l.Doc.Shadows {
				t.Errorf("office_fill must not cast: %+v", l.Doc)
			}
		case l.Object == "office_sun":
			if s := l.Doc.Shadow; !l.Doc.Shadows || s.Cascades != 2 || s.MaxDistance != 48 || s.Opacity != .65 || s.Softness != 1.5 {
				t.Errorf("office_sun: %+v", l.Doc)
			}
		}
	}
	if points != len(layout.Rooms) || points > 16 {
		t.Fatalf("%d room lamps for %d rooms", points, len(layout.Rooms))
	}
}

// Staff keep a 40k sculpt plus the rigid head ornaments.
const staffTriangles = 45_000

func TestOfficeSceneStaff(t *testing.T) {
	doc, scene := officeSceneFixture(t)
	toon := map[string]bool{}
	triangles := map[string]int{}
	for _, d := range scene.Drawables {
		if !strings.HasPrefix(d.Object, "staff_") {
			continue
		}
		if d.Skin == nil {
			t.Errorf("%s is not skinned", d.Object)
		}
		for _, p := range d.Parts {
			triangles[d.Object] += len(p.Mesh.Indices) / 3
		}
		if d.Shadow.CastsShadow() {
			t.Errorf("%s casts a shadow", d.Object)
		}
		if d.VisibilityRange.End < overviewReach {
			t.Errorf("%s is drawn only %.1f m out; the turned overview sees people %.1f m away", d.Object, d.VisibilityRange.End, overviewReach)
		}
		for _, p := range d.Parts {
			m := p.Material
			if m.HasOutline() || m.OutlineWidth != 0 {
				t.Errorf("%s has an outline", d.Object)
			}
			switch {
			case m.BaseColorTexture == nil || d.Skin != nil && !m.Unlit:
				// rig.py exports a skinned character's face unlit; the rest of its texture is cel shaded.
				if m.Shading != scenemodel.MaterialToon {
					t.Errorf("%s is not cel shaded", d.Object)
				}
				toon[d.Object] = true
			case !m.Unlit:
				t.Errorf("%s: painted face must be unlit", d.Object)
			}
		}
	}
	models := map[string]string{}
	for _, l := range doc.Layers {
		for _, o := range l.Objects {
			models[o.ID] = o.Model
		}
	}
	for _, m := range staffModels {
		for n := range staffPerModel {
			id := staffID(m, n)
			if !toon[id] {
				t.Errorf("missing staff %s", id)
			}
			// Keep the dedicated staff rig even when the role is also on stage.
			if want := "models/" + m + "_staff.glb"; models[id] != want {
				t.Errorf("%s draws %s, want %s", id, models[id], want)
			}
			if triangles[id] < 40_000 || triangles[id] > staffTriangles {
				t.Errorf("%s draws %d triangles, want 40000..%d", id, triangles[id], staffTriangles)
			}
			if scene.Objects[id].FindByName("head") == nil {
				t.Errorf("%s: missing head joint", id)
			}
		}
	}
	for i := range len(staffModels) * staffPerModel {
		if scene.Objects[fmt.Sprint("shade", staffShades+i)] == nil {
			t.Errorf("missing shade%d", staffShades+i)
		}
	}
	// The cast keeps its outlines.
	for _, d := range scene.Drawables {
		if d.Object == "mira" {
			outlined := false
			for _, p := range d.Parts {
				outlined = outlined || p.Material.HasOutline()
			}
			if !outlined {
				t.Fatal("the current room's cast lost its outline")
			}
		}
	}
}

// TestSkinnedInstances checks that every skinned character instance, the cast and the staff pool, deforms on its own: its skin binds the joint nodes pose.go finds by name under that instance, and posing one instance moves only its joint matrices.
func TestSkinnedInstances(t *testing.T) {
	_, scene := officeSceneFixture(t)
	skins := map[string]*scenemodel.Drawable{}
	for _, d := range scene.Drawables {
		if d.Skin != nil {
			skins[d.Object] = d
		}
	}
	ids := []string{"ceo", "mira", "ken", "luna", "hire1", "hire2", "hire3"}
	for _, m := range staffModels {
		for n := range staffPerModel {
			ids = append(ids, staffID(m, n))
		}
	}
	seen := map[*scene3d.Node]string{}
	for _, id := range ids {
		d := skins[id]
		if d == nil {
			t.Fatalf("%s is not skinned", id)
		}
		// Check the source mesh before the runtime Loop pass. A dense mesh cannot recover a blurred face or clipped highlights from the showcase emission map.
		minEdge := 4096
		if strings.HasPrefix(id, "staff_") {
			minEdge = 2048
		}
		faces, triangles, ornaments := 0, 0, 0
		for _, p := range d.Parts {
			triangles += len(p.Mesh.Indices) / 3
			if p.Material.BaseColorTexture == nil {
				ornaments++
				if p.Skin == nil || len(p.Skin.Joints) != len(p.Mesh.Positions) {
					t.Fatalf("%s has an unbound ornament", id)
				}
				for k, joints := range p.Skin.Joints {
					if p.Skin.Weights[k].X != 1 || d.Skin.Joints[joints[0]].Name != "head" {
						t.Fatalf("%s ornament vertex %d slips during head turns", id, k)
					}
				}
			}
			if !p.Material.Unlit {
				continue
			}
			faces++
			tex := p.Material.BaseColorTexture
			if tex == nil || tex.Image == nil || min(tex.Image.Bounds().Dx(), tex.Image.Bounds().Dy()) < minEdge {
				t.Errorf("%s needs a painted face at least %d pixels across", id, minEdge)
			}
			if p.Material.Emissive != (vec{}) {
				t.Errorf("%s doubles the painted face with emission", id)
			}
		}
		if ornaments != 4 {
			t.Errorf("%s needs filigree, enamel, crystal and pearl, got %d materials", id, ornaments)
		}
		if faces != 1 || minEdge == 4096 && triangles < 115_000 {
			t.Errorf("%s has %d painted faces and %d source triangles", id, faces, triangles)
		}
		root := scene.Objects[id]
		for _, name := range jointNames[:jShoeL] {
			n := root.FindByName(name)
			if n == nil || !slices.Contains(d.Skin.Joints, n) {
				t.Fatalf("%s: %s is not a joint of its skin", id, name)
			}
			if other, ok := seen[n]; ok {
				t.Fatalf("%s shares its %s joint with %s", id, name, other)
			}
			seen[n] = id
			if q := n.Local.Rot; q != math3d.QuatIdentity() {
				t.Fatalf("%s: %s rest rotation %v, pose.go expects identity", id, name, q)
			}
		}
	}
	before := make([][]math3d.Mat4, len(ids))
	for i, id := range ids {
		before[i] = skins[id].Skin.JointMatrices(nil, skins[id].Node)
	}
	posed := slices.Index(ids, staffID("mira", 0))
	scene.Objects[ids[posed]].FindByName("cuffL").SetRotation(math3d.QuatFromEuler(-1.2, 0, 0))
	for i, id := range ids {
		after := skins[id].Skin.JointMatrices(nil, skins[id].Node)
		if moved := !slices.Equal(before[i], after); moved != (i == posed) {
			t.Errorf("%s: joint matrices moved %v after posing %s", id, moved, ids[posed])
		}
	}
}

// Embedded model budgets, in bytes. The office rooms hold only their own geometry; the generated props they share are embedded once, as models/prop_*.glb.
const (
	modelsBudget      = 134_000_000 // every embedded models/*.glb
	officeRoomsBudget = 7_600_000   // models/office_*.glb including baked workstation hardware
)

func TestModelBudgets(t *testing.T) {
	files, err := fs.Glob(assets, "models/*.glb")
	if err != nil {
		t.Fatal(err)
	}
	var all, rooms int64
	for _, f := range files {
		info, err := fs.Stat(assets, f)
		if err != nil {
			t.Fatal(err)
		}
		all += info.Size()
		if strings.HasPrefix(path.Base(f), "office_") {
			rooms += info.Size()
		}
	}
	if all > modelsBudget {
		t.Errorf("models/*.glb total %d bytes, budget %d", all, modelsBudget)
	}
	if rooms > officeRoomsBudget {
		t.Errorf("models/office_*.glb total %d bytes, budget %d", rooms, officeRoomsBudget)
	}
}

func TestOfficeSceneGlow(t *testing.T) {
	_, scene := officeSceneFixture(t)
	glow := glowingParts(scene)
	if len(glow) == 0 {
		t.Fatal("no screen, lamp or sign materials in the office models")
	}
	for d, parts := range glow {
		for _, i := range parts {
			if m := d.Parts[i].Material; !m.Unlit && m.Emissive == (vec{}) {
				t.Errorf("%s part %d does not glow", d.Object, i)
			}
		}
	}
	for _, name := range []string{"screen", "lamp.material.yaml", "sign_gold.material.yaml", "sign_teal"} {
		if !glowing(name) {
			t.Errorf("%s must glow", name)
		}
	}
	for _, name := range []string{"screenoff.material.yaml", "snow", "signal", "gold.material.yaml"} {
		if glowing(name) {
			t.Errorf("%s must not glow", name)
		}
	}
}

// Every desk seat finds the one status strip on its monitor's back, and no screen face is mistaken for one.
func TestOfficeSceneStatusStrips(t *testing.T) {
	_, scene := officeSceneFixture(t)
	strips := statusStrips(scene, &layout)
	desks := 0
	for _, r := range layout.Rooms {
		if r.Kind != "desk" {
			continue
		}
		desks++
		seats := strips[r.ID]
		if seats == nil {
			t.Errorf("%s: no status strips", r.ID)
			continue
		}
		for n := range r.Seats {
			if got := len(seats[n]); got != 1 {
				t.Errorf("%s seat %d: %d status strips, want 1", r.ID, n, got)
			}
		}
	}
	if desks == 0 || len(strips) != desks {
		t.Errorf("status strips in %d rooms, want the %d desk rooms", len(strips), desks)
	}
}

// The office objects in office.scene.yaml follow office.layout.json.
func TestOfficeSceneLayout(t *testing.T) {
	data, err := assets.ReadFile("office.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	objects := map[string]sceneformat.ObjectDoc{}
	var walk func([]sceneformat.ObjectDoc)
	walk = func(list []sceneformat.ObjectDoc) {
		for _, o := range list {
			objects[o.ID] = o
			walk(o.Children)
		}
	}
	for _, l := range doc.Layers {
		walk(l.Objects)
	}

	// Each shared furniture model is embedded once and placed by the layout.
	furniture, err := fs.Glob(assets, "models/prop_*.glb")
	if err != nil {
		t.Fatal(err)
	}
	placed := make(map[string]bool)
	for _, o := range objects {
		if strings.HasPrefix(o.Model, "models/prop_") {
			placed[o.Model] = true
		}
	}
	for _, file := range furniture {
		if !placed[file] {
			t.Errorf("embedded furniture has no placement in office.scene.yaml: %s", file)
		}
		delete(placed, file)
	}
	for file := range placed {
		t.Errorf("missing shared furniture model: %s", file)
	}

	for _, r := range layout.Rooms {
		room, ok := objects["room_"+r.ID]
		if !ok {
			t.Errorf("missing room_%s", r.ID)
			continue
		}
		if room.X != r.Center[0] || room.PosZ != r.Center[1] || room.Model != "models/office_"+r.ID+".glb" || room.Visible == nil || *room.Visible {
			t.Errorf("room_%s: at (%v, %v) model %s visible %v", r.ID, room.X, room.PosZ, room.Model, room.Visible)
		}
		lamp := objects["lamp_"+r.ID]
		if lamp.X != r.Lamp[0] || lamp.Y != r.Lamp[1] || lamp.PosZ != r.Lamp[2] {
			t.Errorf("lamp_%s at (%v, %v, %v), layout %v", r.ID, lamp.X, lamp.Y, lamp.PosZ, r.Lamp)
		}
		// Only a solid back wall hides what stands behind it; glass and open zones carry no occluder.
		if len(r.Occluders) == 0 {
			if _, ok := objects["wall_"+r.ID]; ok {
				t.Errorf("wall_%s occludes an open room", r.ID)
			}
			continue
		}
		oc, wall := r.Occluders[0], objects["wall_"+r.ID]
		want := [3]float32{oc.Max[0] - oc.Min[0], oc.Height, oc.Max[1] - oc.Min[1]}
		if wall.Occluder == nil || wall.Occluder.Mode != sceneformat.OccluderBox {
			t.Errorf("wall_%s is not a box occluder", r.ID)
			continue
		}
		size, center := wall.Occluder.EffectiveSize(), wall.Occluder.EffectiveCenter()
		if !officeNear(size[0], want[0]) || !officeNear(size[1], want[1]) || !officeNear(size[2], want[2]) || !officeNear(center[1], oc.Height/2) ||
			!officeNear(wall.X, (oc.Min[0]+oc.Max[0])/2) || !officeNear(wall.PosZ, (oc.Min[1]+oc.Max[1])/2) {
			t.Errorf("wall_%s does not match its layout occluder %+v", r.ID, oc)
		}
	}
	// Lamps, walls and generated props are children of a room or floor object and hide with it.
	for id, o := range objects {
		if officeObject(id) && !strings.HasPrefix(id, "lamp_") && !strings.HasPrefix(id, "wall_") && !strings.HasPrefix(id, "prop_") && (o.Visible == nil || *o.Visible) {
			t.Errorf("%s must start hidden", id)
		}
	}
}

func officeNear(a, b float32) bool { return a-b < 1e-4 && b-a < 1e-4 }

func TestLampLit(t *testing.T) {
	var crews [12]Crew
	crews[0] = Crew{Room: "product", Names: [4]string{"", "", "", "Ada"}}
	crews[1] = Crew{Room: "design"}
	crews[2] = Crew{Room: "lounge"}
	for _, c := range []struct {
		room  string
		crews *[12]Crew
		lit   bool
	}{
		{"product", &crews, true}, {"design", &crews, false}, {"lounge", &crews, true}, {"lobby", &crews, true}, {"design", nil, true},
	} {
		if got := lampLit(c.room, c.crews); got != c.lit {
			t.Errorf("lampLit(%s, %v) = %v", c.room, c.crews != nil, got)
		}
	}
}

// TestStatusStrips finds a status strip on every desk of every desk room and pulses only the active typist's.
func TestStatusStrips(t *testing.T) {
	_, scene := officeSceneFixture(t)
	w := world{built: scene, keys: input.NewActions(), office: true}
	s := w.officeNodes()
	for _, r := range layout.Rooms {
		if r.Kind != "desk" {
			continue
		}
		seats := s.strips[r.ID]
		if seats == nil {
			t.Fatalf("%s has no status strips", r.ID)
		}
		for n, strip := range seats {
			if len(strip) == 0 {
				t.Errorf("%s seat %d has no status strip", r.ID, n)
			}
		}
	}
	crews := []Crew{{Room: "engineering", Phase: "building", Active: 2, Names: [4]string{"Ken", "a", "b", "c"}}}
	seats := s.strips["engineering"]
	s.pulseStrips(crews, .25/typingGlance)
	on := seats[2][0].m.BaseColor
	s.pulseStrips(crews, .75/typingGlance)
	if off := seats[2][0].m.BaseColor; math.Abs(float64(on.Y-off.Y)) < .3 {
		t.Errorf("the active strip does not pulse: %v then %v", on, off)
	}
	for _, n := range []int{0, 1, 3} {
		if p := seats[n][0]; p.m.BaseColor != p.lit {
			t.Errorf("idle seat %d's strip changed to %v", n, p.m.BaseColor)
		}
	}
	crews[0].Phase = "planning"
	s.pulseStrips(crews, 0)
	if p := seats[2][0]; p.m.BaseColor != p.lit || p.m.Emissive != p.emissive {
		t.Error("a strip keeps pulsing after the typing stops")
	}
}

// The office grades the cel bands and keeps the painted colours; campus keeps its hard bands and darkened colours.
func TestOfficeSceneCastLook(t *testing.T) {
	if (&world{office: true}).look() != officeCast || (&world{}).look() != campusCast {
		t.Fatal("each stage must use its own cast look")
	}
	_, campus := officeSceneFixture(t)
	data, err := assets.ReadFile("office.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	office, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
	if err != nil {
		t.Fatal(err)
	}
	shadeCast(office, officeCast)
	checked := 0
	for i, d := range office.Drawables {
		if d.Object != "mira" && d.Object != "staff_ken_0" {
			continue
		}
		for j, p := range d.Parts {
			m, c := p.Material, campus.Drawables[i].Parts[j].Material
			if m.Unlit {
				// Painted faces and sashes stay as painted.
				continue
			}
			if m.Shading != scenemodel.MaterialToon || m.Toon != officeCast.toon || c.Toon != campusCast.toon {
				t.Fatalf("%s: toon %+v, campus %+v", d.Object, m.Toon, c.Toon)
			}
			if !officeNear(c.BaseColor.X, m.BaseColor.X*campusCast.shade) || c.BaseColor.W != m.BaseColor.W {
				t.Fatalf("%s: office colour %v, campus %v", d.Object, m.BaseColor, c.BaseColor)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no cel-shaded cast parts checked")
	}
	if officeCast.toon.Smoothness <= campusCast.toon.Smoothness || officeCast.toon.Rim <= campusCast.toon.Rim {
		t.Errorf("the office ramp must be softer than campus: %+v", officeCast.toon)
	}
}

func TestWallSightline(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	s := w.officeNodes()
	for _, wall := range s.walls {
		if len(wall.surfaces) == 0 {
			t.Fatalf("no surfaces for %s", wall.node.Name)
		}
		surface := wall.surfaces[0]
		bounds := surface.node.WorldBounds()
		if bounds.Empty() {
			t.Fatal("missing mesh bounds")
		}
		center := bounds.Center()
		normal := vec{X: wall.normal[0] * 5, Z: wall.normal[1] * 5}
		player := center.Sub(normal).Sub(vec{Y: .85})
		for _, tc := range []struct {
			eye             vec
			follow, blocked bool
		}{
			{center.Add(normal), true, true},
			{center.Add(normal), false, false},
			{center.Sub(normal).Sub(normal), true, false},
		} {
			s.wallSightline(tc.eye, player, tc.follow)
			if tc.blocked {
				if surface.m.AlphaMode != render3d.AlphaBlend || surface.m.BaseColor.W != surface.alpha*.22 {
					t.Fatalf("%s blocking camera", wall.node.Name)
				}
			} else if surface.m.BaseColor.W != surface.alpha || surface.m.AlphaMode != surface.mode {
				t.Fatalf("%s lost original material", wall.node.Name)
			}
		}
	}
}

func TestOfficeWallHeight(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	s := w.officeNodes()
	sides := map[string]int{}
	facades := map[[2]float32]int{}
	for _, c := range s.walls {
		if c.facade {
			facades[c.normal]++
		}
		for side, n := range sideNormal {
			if n == c.normal {
				sides[side]++
			}
		}
		if c.facade {
			if c.height != 3.60 {
				t.Errorf("facade height %.2f m, want 3.60 m", c.height)
			}
		} else if c.height < 2 || c.height > 3 {
			t.Errorf("a wall %.2f m high", c.height)
		}
	}
	for side, n := range sideNormal {
		if facades[n] != 1 {
			t.Fatalf("side %s has %d exterior walls", side, facades[n])
		}
	}
	// Every room has a back wall and decor on it, the two glass rooms three glass walls more, and the floor four exterior walls, the project wall and lift surrounds.
	if want := map[string]int{"n": 2*len(layout.Rooms) + 4, "s": 3, "w": 3, "e": 3}; fmt.Sprint(sides) != fmt.Sprint(want) {
		t.Fatalf("wall sides %v, want %v", sides, want)
	}
	for _, first := range []bool{false, true, false} {
		for i := range 16 {
			w.orbit = float32(i) * math.Pi / 8
			w.elapsed += 1
			w.sceneMode(Floor{Office: true, Room: "lobby", FirstPerson: first})
			for _, wall := range s.walls {
				if wall.node.Local.Scale.Y != 1 || !wall.node.Visible {
					t.Fatalf("%s at orbit %.2f: scale %.2f visible %v", wall.node.Name, w.orbit, wall.node.Local.Scale.Y, wall.node.Visible)
				}
			}
		}
	}
}

// overviewReach is the furthest a corner of the floor is from the overview camera at any turn of the view.
var overviewReach = func() float32 {
	w := &world{office: true}
	w.planner().zoom = zoomFar
	b := layout.Bounds
	var far float32
	for o := float32(-math.Pi); o <= math.Pi; o += .05 {
		w.orbit = o
		w.snapCamera()
		cam := w.camera(1.5)
		for _, c := range [][2]float32{b.Min, b.Max, {b.Min[0], b.Max[1]}, {b.Max[0], b.Min[1]}} {
			far = max(far, cam.Pos.Sub(vec{X: c[0], Y: 1, Z: c[1]}).Len())
		}
	}
	return far
}()

func TestTerraceDoorSlides(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	s := w.officeNodes()
	for _, leaf := range s.terraceLeaves {
		if leaf == nil {
			t.Fatal("missing terrace door geometry")
		}
	}
	// At a fixed viewing angle only the leaves should move, including on the return trip.
	w.orbit = math.Pi
	for _, d := range []float32{-3, -1.2, 0, 1.2, 3, 1.2, 0, -1.2, -3} {
		w.player = terraceCenter(layout.Terrace.Min[1] + d)
		w.elapsed += .4
		w.sceneMode(Floor{Office: true, Room: "lobby"})
		for _, wall := range s.walls {
			if wall.facade && wall.normal == sideNormal["s"] && wall.node.Local.Scale.Y != 1 {
				t.Fatalf("south facade changed height at door offset %.2f: scale %.3f", d, wall.node.Local.Scale.Y)
			}
		}
		a, b := s.terraceLeaves[0].Local.Pos.X, s.terraceLeaves[1].Local.Pos.X
		if a != -b || d == 0 && b < 1.19 || absf(d) == 3 && b != 0 || absf(d) == 1.2 && (b <= 0 || b >= 1.2) {
			t.Errorf("at %.2f door offsets %.2f %.2f", d, a, b)
		}
	}
}

func TestAtriumFurnishings(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	scene := w.officeNodes()
	for i := range scene.furniture {
		f := Floor{Office: true, Room: "lobby", Furniture: i, HidePlants: i == 1}
		w.sceneMode(f)
		for j, node := range scene.furniture {
			if node == nil || node.Visible != (i == j) {
				t.Fatalf("setting %d did not isolate furnishing %d", i, j)
			}
		}
		for _, plant := range scene.plants {
			if plant == nil || plant.Visible == f.HidePlants {
				t.Fatal("atrium plant visibility does not match the floor preference")
			}
		}
	}
}

func TestLiftShaftSupportsBothCars(t *testing.T) {
	floor := buildStudio(t).Objects["office_floor"]
	shaft := floor.FindByName("liftShaft_0")
	if shaft == nil {
		t.Fatal("missing fixed lift shaft")
	}
	for n := shaft.Parent(); n != nil; n = n.Parent() {
		if cutName.MatchString(n.Name) {
			t.Fatalf("shaft moves with cutaway %s", n.Name)
		}
	}
	p, half := shaft.Local.Pos, shaft.Local.Scale.Scale(.5)
	edge := layout.Terrace.Min[1]
	if !officeNear(p.Y+half.Y, 0) || !officeNear(p.Y-half.Y, -12) || !officeNear(p.Z-half.Z, edge) || !officeNear(p.Z+half.Z, edge+1.86) {
		t.Fatalf("shaft does not join the street, slab and cabin: %+v", shaft.Local)
	}
	for _, x := range layout.Lifts {
		if x-.87 < p.X-half.X || x+.87 > p.X+half.X {
			t.Fatalf("unsupported lift at %.2f", x)
		}
	}
}

func TestLiftOcclusion(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	s := w.officeNodes()
	player := vec{X: layout.Lifts[0], Z: layout.Bounds.Max[1] - .4}
	if len(s.liftSurfaces) == 0 || s.liftBounds.Empty() {
		t.Fatal("missing lift bank")
	}
	for _, tc := range []struct {
		offset           vec
		follow, obscured bool
	}{
		{vec{Y: 6, Z: 8}, true, true},
		{vec{Y: 6, Z: 8}, false, false},
		{vec{Y: 6, Z: -8}, true, false},
		{vec{X: 8, Y: 6}, true, false},
	} {
		s.liftSightline(player.Add(tc.offset), player, tc.follow)
		for _, surface := range s.liftSurfaces {
			if alpha := surface.BaseColor.W; alpha <= 0 || (alpha < 1) != tc.obscured {
				t.Fatalf("camera %+v: unexpected lift opacity %.2f", tc, alpha)
			}
		}
	}
}

func TestLiftHeightAcrossViews(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	s := w.officeNodes()
	for _, first := range []bool{false, true, false} {
		for _, angle := range []float32{0, .75, math.Pi / 2, math.Pi, 0} {
			w.orbit = angle
			w.elapsed += 1
			w.sceneMode(Floor{Office: true, Room: "lobby", FirstPerson: first})
			for i := range s.liftLeaves {
				for _, node := range []*scene3d.Node{s.liftLeaves[i][0], s.liftLeaves[i][1], s.liftDigits[i][0], s.liftDigits[i][1]} {
					if !officeNear(node.WorldTransform().Scale.Y, 1) {
						t.Fatalf("lift %s compressed at angle %.2f, first person %v", node.Name, angle, first)
					}
				}
			}
		}
	}
}

func TestLiftDoorsAndIndicators(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	s := w.officeNodes()
	for _, car := range []int{1, 2, 0} {
		w.elapsed++
		w.sceneMode(Floor{Office: true, Room: "lobby", Upper: car == 2, Lift: car})
		for i, pair := range s.liftLeaves {
			travel := float32(0)
			if car == i+1 {
				travel = .56
			}
			if pair[0].Local.Pos.X != -travel || pair[1].Local.Pos.X != travel {
				t.Fatalf("wrong door position for lift %d", i)
			}
			if s.liftDigits[i][0].Visible != (car != 2) || s.liftDigits[i][1].Visible != (car == 2) {
				t.Fatal("incorrect floor indicator")
			}
		}
	}
}
