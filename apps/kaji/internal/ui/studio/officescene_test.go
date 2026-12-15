package studio

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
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
	shadeCast(scene)
	return doc, scene
}

// officeObject reports whether a scene object belongs to the office floor and must stay hidden on campus.
func officeObject(id string) bool {
	for _, prefix := range []string{"office_", "room_", "lamp_", "wall_", "staff_"} {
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
	if opts := w.rendererOptions(); opts != (scenemodel.RendererOptions{Retained: true}) {
		t.Fatalf("campus renderer options changed: %+v", opts)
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
	if opts.ShadowResolution != 2048 || !opts.Retained {
		t.Fatalf("office renderer options: %+v", opts)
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
			if s := l.Doc.Shadow; !l.Doc.Shadows || s.Cascades != 2 || s.MaxDistance != 60 || s.Opacity != .45 {
				t.Errorf("office_sun: %+v", l.Doc)
			}
		}
	}
	if points != len(layout.Rooms) || points > 16 {
		t.Fatalf("%d room lamps for %d rooms", points, len(layout.Rooms))
	}
}

func TestOfficeSceneStaff(t *testing.T) {
	_, scene := officeSceneFixture(t)
	toon := map[string]bool{}
	for _, d := range scene.Drawables {
		if !strings.HasPrefix(d.Object, "staff_") {
			continue
		}
		if d.Shadow.CastsShadow() {
			t.Errorf("%s casts a shadow", d.Object)
		}
		if d.VisibilityRange.End <= 0 {
			t.Errorf("%s has no visibility range", d.Object)
		}
		for _, p := range d.Parts {
			m := p.Material
			if m.HasOutline() || m.OutlineWidth != 0 {
				t.Errorf("%s has an outline", d.Object)
			}
			if m.BaseColorTexture == nil {
				if m.Shading != scenemodel.MaterialToon {
					t.Errorf("%s is not cel shaded", d.Object)
				}
				toon[d.Object] = true
			} else if !m.Unlit {
				t.Errorf("%s: painted face must be unlit", d.Object)
			}
		}
	}
	for _, m := range staffModels {
		for n := range staffPerModel {
			id := staffID(m, n)
			if !toon[id] {
				t.Errorf("missing staff %s", id)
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
	for id, o := range objects {
		if officeObject(id) && !strings.HasPrefix(id, "lamp_") && !strings.HasPrefix(id, "wall_") && (o.Visible == nil || *o.Visible) {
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
