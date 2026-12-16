package studio

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/render3d"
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
	shadeCast(scene, campusCast)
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
		if d.VisibilityRange.End < overviewReach {
			t.Errorf("%s is drawn only %.1f m out; the turned overview sees people %.1f m away", d.Object, d.VisibilityRange.End, overviewReach)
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

func TestOfficeArchitecturalFinishes(t *testing.T) {
	_, scene := officeSceneFixture(t)
	seen := map[string]bool{}
	officeParts(scene, func(d *scenemodel.Drawable, part int, material string) {
		if d.Object == "office_floor" && (material == "limestone" || material == "ash") {
			if d.Parts[part].Material.BaseColorTexture == nil {
				t.Errorf("%s has no surface texture", material)
			}
			seen[material] = true
		}
	})
	if !seen["limestone"] || !seen["ash"] {
		t.Fatalf("missing architectural surfaces: %v", seen)
	}
}

func TestOfficeWorkstationFinishes(t *testing.T) {
	_, scene := officeSceneFixture(t)
	for _, room := range layout.Rooms {
		if room.Kind != "desk" {
			continue
		}
		var tops, chairs [4]int
		shared := make(map[string]*scenemodel.Texture)
		officeParts(scene, func(d *scenemodel.Drawable, part int, material string) {
			if d.Object != "room_"+room.ID || (material != "oak" && material != "weave") {
				return
			}
			at := d.Node.WorldMatrix().TransformPoint(vec{})
			texture := d.Parts[part].Material.BaseColorTexture
			if texture == nil {
				t.Errorf("%s: missing %s texture", room.ID, material)
			}
			if first := shared[material]; first != nil && first != texture {
				t.Errorf("%s: duplicated %s texture", room.ID, material)
			}
			shared[material] = texture
			for i, seat := range room.Seats {
				p := frame{yaw: -seat.Yaw}.turn(at.Sub(room.at(seat.Pos)))
				if absf(p.X) > 0.01 {
					continue
				}
				if material == "oak" && absf(p.Z-.65) < .01 && absf(p.Y-.7025) < .01 {
					tops[i]++
				}
				if material == "weave" && absf(p.Z+.242) < .01 && absf(p.Y-.721) < .01 {
					chairs[i]++
				}
			}
		})
		if shared["oak"] == shared["weave"] || tops != [4]int{1, 1, 1, 1} || chairs != [4]int{1, 1, 1, 1} {
			t.Errorf("%s: misaligned or missing desk/seat finishes, tops %v, chairs %v", room.ID, tops, chairs)
		}
	}
}

func TestOfficeSharedFurniture(t *testing.T) {
	_, scene := officeSceneFixture(t)
	chairs := map[string]int{"room_lobby": 1, "room_meeting": 5, "office_floor": 1}
	oak := map[string]bool{"room_lobby": false, "room_meeting": false, "room_lounge": false, "office_floor": false}
	officeParts(scene, func(d *scenemodel.Drawable, part int, material string) {
		if _, check := oak[d.Object]; !check || d.Parts[part].Material.BaseColorTexture == nil {
			return
		}
		if material == "oak" {
			oak[d.Object] = true
		} else if material == "weave" {
			chairs[d.Object]--
		}
	})
	for id, hasOak := range oak {
		if !hasOak || chairs[id] != 0 {
			t.Errorf("%s: oak %t, missing chairs %d", id, hasOak, chairs[id])
		}
	}
	lobby, _ := layoutRoom("lobby")
	if gap := lobby.Obstacles[0].Min[1] - lobby.Seats[0].Pos[1]; gap < .29 || gap > .38 {
		t.Errorf("receptionist is %.2f m from the work surface", gap)
	}
}

// Each desk has one activity strip, independent of monitor and desk accessories.
func TestOfficeSceneStatusStrips(t *testing.T) {
	_, scene := officeSceneFixture(t)
	// Check the exported geometry, not just the seat count. A rotated monitor belongs in front of its operator.
	officeParts(scene, func(d *scenemodel.Drawable, part int, material string) {
		id, found := strings.CutPrefix(d.Object, "room_")
		r, ok := layoutRoom(id)
		if !found || !ok || r.Kind != "desk" || material != "screen" {
			return
		}
		at := d.Node.WorldMatrix().TransformPoint(vec{})
		if at.Y > stripTop {
			return
		}
		for _, s := range r.Seats {
			delta := at.Sub(r.at(s.Pos))
			local := frame{yaw: -s.Yaw}.turn(delta)
			if absf(local.X) < .48 && local.Z > .45 && local.Z < .94 {
				return
			}
		}
		t.Errorf("%s: status strip at %v faces no workstation", id, r.local(at))
	})
	strips := statusStrips(scene)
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
			if m.BaseColorTexture != nil {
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

// TestWallCut decides which wall sides are cut away as the view turns: the sides facing the camera go down, the far sides and those seen edge-on stay up.
func TestWallCut(t *testing.T) {
	for _, c := range []struct {
		orbit float32
		cut   string
	}{
		{0, "s"},                // looking north from the south
		{math.Pi / 2, "e"},      // looking west from the east
		{math.Pi, "n"},          // looking south from the north
		{-math.Pi / 2, "w"},     // looking east from the west
		{3 * math.Pi / 4, "ne"}, // looking south-west from the north-east
		{-math.Pi / 4, "sw"},    // looking north-east from the south-west
	} {
		for side, n := range sideNormal {
			if got, want := wallCut(n, c.orbit), strings.Contains(c.cut, side); got != want {
				t.Errorf("orbit %.2f: side %s cut %v, want %v", c.orbit, side, got, want)
			}
		}
	}
}

// TestOfficeCutaway finds the wall groups the models export and lowers the ones facing the camera, easing over cutEase, with decor hidden once its wall is down.
func TestOfficeCutaway(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	s := w.officeNodes()
	sides := map[string]int{}
	for _, c := range s.walls {
		for side, n := range sideNormal {
			if n == c.normal {
				sides[side]++
			}
		}
		if c.height < 2 || c.height > 3 {
			t.Errorf("a wall %.2f m high", c.height)
		}
	}
	// Every room has a back wall and decor on it, the two glass rooms three glass walls more, and the floor its window wall, the CEO wall and logo, and the project board.
	if want := map[string]int{"n": 2*len(layout.Rooms) + 4, "s": 2, "w": 2, "e": 2}; fmt.Sprint(sides) != fmt.Sprint(want) {
		t.Fatalf("wall sides %v, want %v", sides, want)
	}
	f := Floor{Office: true, Room: "lobby"}
	w.orbit = math.Pi
	w.sceneMode(f)
	for _, c := range s.walls {
		low := c.normal == sideNormal["n"]
		if sy := c.node.Local.Scale.Y; low != (sy < 1) || low && math.Abs(float64(sy*c.height-wainscot)) > 1e-3 {
			t.Errorf("looking south, a wall facing %v is %.2f of its height", c.normal, sy)
		}
		if c.decor && c.node.Visible == low {
			t.Errorf("decor facing %v visible %v", c.normal, c.node.Visible)
		}
	}
	// Turning back north raises them over cutEase, not at once.
	w.orbit = 0
	w.elapsed += cutEase / 2
	w.sceneMode(f)
	var back *cutWall
	for i := range s.walls {
		if c := &s.walls[i]; c.normal == sideNormal["n"] && !c.decor {
			back = c
		}
	}
	if sy := back.node.Local.Scale.Y; sy <= wainscot/back.height || sy >= 1 {
		t.Fatalf("halfway through the ease a back wall is %.2f of its height", sy)
	}
	w.elapsed += cutEase
	w.sceneMode(f)
	if sy := back.node.Local.Scale.Y; sy != 1 {
		t.Fatalf("after the ease a back wall is %.2f of its height", sy)
	}
}

// overviewReach is the furthest a corner of the floor is from the overview camera at any turn of the view.
var overviewReach = func() float32 {
	w := &world{office: true}
	w.planner().zoom = len(zoomDistances) - 1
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

func TestStudioOfficeWardrobeAndFurniture(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	s := w.officeNodes()
	for style := 0; style < 3; style++ {
		w.sceneMode(Floor{Office: true, Room: "lobby", Furniture: style, Finish: style, HidePlants: style == 2})
		for i, p := range s.furniture {
			if p == nil || p.Visible != (style == i) {
				t.Fatalf("furniture %d at style %d", i, style)
			}
		}
		for _, p := range s.plants {
			if p == nil || p.Visible == (style == 2) {
				t.Fatalf("plants at style %d", style)
			}
		}
	}
	for i, model := range staffModels {
		for _, id := range []string{castModels[model], staffID(model, 0)} {
			rig := w.crowdState().rig(w.built.Objects[id])
			for style := 0; style < 4; style++ {
				rig.dress(1 + i + style*len(staffModels))
				if rig.pin == nil || rig.pin.Visible != (style == 0) || rig.shawl != nil && rig.shawl.Visible != (style == 0) {
					t.Fatalf("%s has overlapping outfit layers at style %d", id, style)
				}
				for k, a := range rig.accessories {
					j := rig.jackets[k]
					if a == nil || j == nil || a.Visible != (style == k+1) || j.Visible != a.Visible {
						t.Fatalf("%s does not wear style %d", id, style)
					}
				}
			}
			rig.dress(0)
			if rig.locks == nil || rig.locks.Local.Scale.Y != 1 || rig.jackets[2].Visible || !rig.pin.Visible || rig.shawl != nil && !rig.shawl.Visible {
				t.Fatalf("campus did not restore %s", id)
			}
		}
	}
}

func TestOfficeCloseupAddress(t *testing.T) {
	a := stance{}
	a.joints[jHead] = [3]float32{.28, .1, .12}
	work := a
	talk := Crew{Room: "meeting", Active: 1}
	a.address(talk, 1, .25, 0)
	if a != work {
		t.Fatal("desk pose changed before approaching")
	}
	a.address(talk, 1, .25, 1)
	if a.joints[jHead][0] >= 0 {
		t.Fatal("speaker still looking at the desk")
	}
	previous := a
	a.address(talk, 1, .7, 1)
	if a == previous {
		t.Fatal("speaker never nods")
	}
}

func TestOfficeFaceRig(t *testing.T) {
	w := world{built: buildStudio(t), office: true, room: "meeting"}
	faces := w.officeNodes().faces
	if err := w.officeNodes().validateFaces(); err != nil {
		t.Fatal(err)
	}
	for _, id := range castModels {
		d := faces[id]
		if d == nil {
			t.Fatalf("missing facial mesh for %s", id)
		}
		for _, v := range d.MorphWeights() {
			if v != 0 {
				t.Fatalf("non-neutral rest expression on %s", id)
			}
		}
		for i, name := range []string{"Blink", "Speak", "Smile", "Concern", "Glance"} {
			if d.MorphTargetIndex(name) != i {
				t.Fatalf("%s: %s at %d in %v", id, name, i, d.MorphTargetNames())
			}
		}
	}
	c := Crew{Room: "meeting", Phase: "building", Active: 1}
	c.Names[1], c.Employees[1], c.Looks[1] = "Ari", "employee-ari", 14
	f := Floor{Room: c.Room, Active: c.Active, Names: c.Names, Office: true, Crews: &[12]Crew{c}}
	w.focus, w.closeup, w.elapsed = 1, 1, 1.52
	w.poseOffice(f, w.camera(1.6))
	if weights := faces["ken"].MorphWeights(); weights[0] < .99 || weights[1] <= 0 {
		t.Fatalf("speaker %v", weights)
	}
	f.Crews[0].Looks[1] = 18
	w.poseOffice(f, w.camera(1.6))
	if faces["ken"].MorphWeights()[0] != 0 || faces["hire3"].MorphWeights()[0] < .99 {
		t.Fatal("expression did not follow the selected employee")
	}
	w.closeup = 0
	w.poseOffice(f, w.camera(1.6))
	for _, v := range faces["hire3"].MorphWeights() {
		if v != 0 {
			t.Fatalf("expression leaked to overview %v close=%v seat=%v room=%v", faces["hire3"].MorphWeights(), w.closeup, w.crowd.models[0], w.office)
		}
	}
}
