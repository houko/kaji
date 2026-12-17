package studio

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func TestOfficeDetail(t *testing.T) {
	for _, uniforms := range []bool{false, true} {
		scene := buildCast(t, uniforms)
		shadeCast(scene, officeCast)
		triangles := func(object string) int {
			total := 0
			for _, d := range scene.Drawables {
				if d.Object == object {
					for _, p := range d.Parts {
						total += len(p.Mesh.Indices) / 3
					}
				}
			}
			return total
		}
		cast := triangles("ceo")
		chair := triangles("prop_engineering_2")
		original := len(scene.Drawables)
		world := &world{built: scene, office: true, room: "engineering"}
		if err := addOfficeDetail(scene); err != nil {
			t.Fatal(err)
		}
		if err := world.officeNodes().validateFaces(); uniforms && err != nil {
			t.Fatal(err)
		}
		if triangles("ceo") <= cast {
			t.Errorf("player mesh unchanged, uniforms=%t triangles=%d", uniforms, cast)
		}
		if chair == 0 || triangles("prop_engineering_2") <= chair {
			t.Fatal("chair mesh was not refined")
		}
		count := 0
		for _, d := range scene.Drawables[original:] {
			if d.Node.LocalBounds.Empty() || !strings.HasPrefix(d.Node.Name, "detail_") {
				t.Fatal(d.Node.Name)
			}
			for _, p := range d.Parts {
				if int(p.MeshID) >= scene.Meshes || int(p.MaterialID) >= scene.Materials {
					t.Fatal("unregistered mesh or material")
				}
				if err := p.Mesh.Validate(); err != nil {
					t.Fatalf("%s: %v", d.Node.Name, err)
				}
				if len(p.Mesh.Positions) != len(p.VertexColors) {
					t.Fatal("unpainted fitting")
				}
				count += len(p.Mesh.Indices) / 3
			}
		}
		if count > 140000 || len(scene.Drawables)-original > 22 {
			t.Fatalf("detail budget exceeded: %d triangles, %d batches", count, len(scene.Drawables)-original)
		}
		engineering := map[*scenemodel.Texture]bool{}
		panels := map[*scenemodel.Texture]bool{}
		displays := map[string]int{}
		officeParts(scene, func(d *scenemodel.Drawable, i int, name string) {
			r, _ := officeRoom(d.Object)
			if name == "screen" && d.Parts[i].Material.BaseColorTexture != nil {
				displays[r]++
				if d.Object == "room_ops" {
					panels[d.Parts[i].Material.BaseColorTexture] = true
				}
				if d.Object == "room_launch" {
					t.Fatal("countdown face covered")
				}
				if r == "engineering" && strings.HasPrefix(d.Object, "prop_") {
					engineering[d.Parts[i].Material.BaseColorTexture] = true
				}
			}
		})
		if len(panels) != 6 {
			t.Errorf("expected six different wall displays, got %d", len(panels))
		}
		if len(engineering) != 2 {
			t.Fatalf("expected complementary monitors, got %d textures", len(engineering))
		}
		for _, room := range layout.Rooms {
			if scene.Objects["room_"+room.ID].FindByName("detail_"+room.ID) == nil {
				t.Fatal(room.ID)
			}
			if room.Kind == "desk" && displays[room.ID] < 4 {
				t.Errorf("%s: %d displays", room.ID, displays[room.ID])
			}
		}
		t.Logf("uniforms=%t player %d to %d triangles, extra static triangles %d in %d batches", uniforms, cast, triangles("ceo"), count, len(scene.Drawables)-original)
		for _, d := range scene.Drawables[:original] {
			for _, p := range d.Parts {
				if p.Skin != nil && (len(p.Mesh.Positions) != len(p.Skin.Weights) || len(p.Mesh.Positions) != len(p.Skin.Joints)) {
					t.Fatalf("%s: invalid skin", d.Object)
				}
			}
		}
	}
}
