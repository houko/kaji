package studio

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func addOfficeDetail(scene *scenemodel.Built) error { return fitStorey(scene, &layout, "") }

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
		original, baseMaterials := len(scene.Drawables), scene.Materials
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
		if count > 180_000 || len(scene.Drawables)-original > 22 {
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
		finishes := map[string]bool{}
		floorBindings := map[uint32]bool{}
		normalMapped := 0
		for _, d := range scene.Drawables[:original] {
			for _, p := range d.Parts {
				m := p.Material
				if tex := m.BaseColorTexture; tex != nil {
					switch tex.Name {
					case "finish-parquet", "finish-woven", "finish-stone":
						finishes[tex.Name] = true
						if floorBindings[p.MaterialID] || int(p.MaterialID) < baseMaterials {
							t.Fatalf("%s needs an independent floor material, got %d", tex.Name, p.MaterialID)
						}
						floorBindings[p.MaterialID] = true
						if min(m.UVTransform.Scale[0], m.UVTransform.Scale[1]) <= 1 {
							t.Errorf("%s: stretched floor texture on %s", d.Object, tex.Name)
						}
					}
				}
				if strings.HasPrefix(d.Object, "prop_") && m.NormalTexture != nil {
					normalMapped++
					if scene.Objects[d.Object].FindByName("fittings") == nil {
						t.Fatalf("%s is missing its sculpted fittings", d.Object)
					}
					if m.MetallicRoughnessTexture == nil || len(p.Mesh.Tangents) != len(p.Mesh.Positions) || m.Unlit {
						t.Fatalf("%s lost its tangent frame or surface material", d.Object)
					}
				}
				if p.Skin != nil && (len(p.Mesh.Positions) != len(p.Skin.Weights) || len(p.Mesh.Positions) != len(p.Skin.Joints)) {
					t.Fatalf("%s: invalid skin", d.Object)
				}
			}
		}
		if normalMapped == 0 || len(finishes) != 3 {
			t.Fatalf("normal-mapped props %d, floor finishes %v", normalMapped, finishes)
		}
	}
}

func TestFlatLiftDoors(t *testing.T) {
	w := &world{built: buildStudio(t), office: true, room: "lobby"}
	if err := addOfficeDetail(w.built); err != nil {
		t.Fatal(err)
	}
	s := w.officeNodes()
	for _, car := range []int{0, 1, 2, 0} {
		w.elapsed++
		w.sceneMode(Floor{Office: true, Room: "lobby", Lift: car, Upper: car == 2})
		for i, pair := range s.liftLeaves {
			var edges [2]float32
			for j, leaf := range pair {
				skins := 0
				for _, child := range leaf.Children() {
					if !child.Visible {
						continue
					}
					if child.Local.Scale.Z > .05 {
						continue
					}
					skins++
					bounds := child.WorldBounds()
					center := layout.Lifts[i]
					if bounds.Min.X < center-1.14 || bounds.Max.X > center+1.14 {
						t.Fatalf("lift %d escapes its wall pocket", i)
					}
					if bounds.Size().Y < 2.19 || absf(bounds.Size().X-.566) > .001 {
						t.Fatalf("exposed trim on %s", child.Name)
					}
					edges[j] = bounds.Max.X
					if j == 1 {
						edges[j] = bounds.Min.X
					}
				}
				if skins != 1 {
					t.Fatalf("%s has %d visible skins", leaf.Name, skins)
				}
			}
			gap := float32(.008)
			if car == i+1 {
				gap += 1.12
			}
			if absf(edges[1]-edges[0]-gap) > .0001 {
				t.Fatalf("lift %d: got gap %.4f, want %.4f", i, edges[1]-edges[0], gap)
			}
		}
	}
}

func TestFurnitureDistance(t *testing.T) {
	scene, err := prepareLevel(true, staffCapacity{}, false, building(1, true), "")
	if err != nil {
		t.Fatal(err)
	}
	w := &world{built: scene, office: true}
	pairs := 0
	for _, n := range w.officeNodes().rigid {
		lod, ok := n.UserData.(*furnitureDistance)
		if !ok {
			continue
		}
		pairs++
		center := n.WorldBounds().Center()
		for _, check := range []struct {
			dist     float32
			wantNear bool
		}{{10, true}, {45, false}, {33, false}, {12, true}, {33, true}} {
			cam := w.camera(1.6)
			cam.Pos = center.Add(vec{Z: check.dist})
			cam.LookAt(center, vec{Y: 1})
			w.cullOffice(cam)
			if n.Enabled != check.wantNear || n.Enabled == lod.far.Enabled {
				t.Fatalf("%s at %f: near %t far %t", n.Name, check.dist, n.Enabled, lod.far.Enabled)
			}
		}
		if pairs == 3 {
			break
		}
	}
	if pairs == 0 {
		t.Fatal("missing distance meshes")
	}
}
