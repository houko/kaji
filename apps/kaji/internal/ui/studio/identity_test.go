package studio

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func TestOfficeSavedLooksAcrossSeats(t *testing.T) {
	c := Crew{Room: "meeting", Names: [4]string{"Tao", "Rin", "Min", "Yi"}, Employees: [4]string{"a", "b", "c", "d"}, Looks: [4]int{2, 8, 14, 20}}
	for _, room := range []string{"meeting", "engineering", "lounge"} {
		c.Room = room
		if faces := chartFaces(c, c.Names); faces != [4]string{"ken", "ken", "ken", "ken"} {
			t.Errorf("%s changed saved faces: %v", room, faces)
		}
	}
	c.Room = "lobby"
	c.Looks = [4]int{0, 1, 7, 13}
	if faces := crewModels(c); faces[0] == "mira" || faces[1] != "mira" || faces[2] != "mira" || faces[3] != "mira" {
		t.Errorf("unsaved lead displaced saved employees: %v", faces)
	}
}

func TestOfficeIdenticalFacesInDialogue(t *testing.T) {
	c := Crew{Room: "meeting", Names: [4]string{"Tao", "Rin", "Min", "Yi"}, Employees: [4]string{"a", "b", "c", "d"}, Looks: [4]int{2, 8, 14, 20}}
	f := Floor{Uniforms: true, Office: true, Room: c.Room, Names: c.Names, Crews: &[12]Crew{c}}
	scene := buildUniformStudio(t)
	w := &world{built: scene, office: true, room: c.Room, elapsed: 1.52}
	if err := w.officeNodes().validateFaces(); err != nil {
		t.Fatal(err)
	}
	// Keep the full floor in view while counting assigned instances across focus changes.
	w.planner().zoom = zoomFar
	overview := w.camera(1.6)
	for _, closeup := range []float32{0, .5, 1, 0} {
		for seat, look := range c.Looks {
			w.closeup, w.focus = closeup, seat
			w.poseOffice(f, overview)
			ken := scene.Objects["ken"]
			if !ken.Visible || w.crowd.rig(ken).look != look {
				t.Fatalf("closeup=%g focus=%d got look %d want %d", closeup, seat, w.crowd.rig(ken).look, look)
			}
			seen := map[int]bool{look: true}
			for n := range staffPerModel {
				ob := scene.Objects[staffID("ken", n)]
				if ob.Visible {
					got := w.crowd.rig(ob).look
					if seen[got] {
						t.Fatalf("duplicate look %d", got)
					}
					seen[got] = true
				}
			}
			want := 4
			if closeup == 1 {
				want = 1
			}
			if len(seen) != want {
				t.Fatalf("closeup=%g focus=%d visible=%v want %d", closeup, seat, seen, want)
			}
			for _, m := range staffModels {
				if m != "ken" && scene.Objects[castModels[m]].Visible {
					t.Fatalf("unexpected model %s", m)
				}
			}
		}
	}
}
func TestOfficeIdenticalFacesFullFloor(t *testing.T) {
	crews := fullCrews()
	for i := range crews {
		for n := range crews[i].Names {
			id := fmt.Sprintf("employee-%d-%d", i, n)
			crews[i].Names[n], crews[i].Employees[n], crews[i].Looks[n] = id, id, 2+6*n
		}
	}
	f := Floor{Uniforms: true, Office: true, Room: crews[0].Room, Names: crews[0].Names, Crews: &crews}
	capacity := staffCapacity{}.grow(f)
	if capacity != (staffCapacity{1: staffLimit}) {
		t.Fatalf("expanded unrelated models: %v", capacity)
	}
	data, err := assets.ReadFile("office.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := capacity.expand(doc); err != nil {
		t.Fatal(err)
	}
	applyUniforms(doc)
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
	if err != nil {
		t.Fatal(err)
	}
	w := &world{office: true, built: scene, room: f.Room}
	w.planner().zoom = zoomFar
	for _, i := range []int{0, 10, 6} {
		f.Room, f.Names = crews[i].Room, crews[i].Names
		w.room = f.Room
		if capacity.grow(f) != capacity {
			t.Fatal("room switch grew the pool")
		}
		w.poseOffice(f, w.camera(1.6))
		byLook := map[int]int{}
		for _, actor := range w.officeNodes().staff[1] {
			if actor.body.Visible != actor.shade.Visible {
				t.Fatal("lost shadow")
			}
			if actor.body.Visible {
				byLook[w.crowd.rig(actor.body).look]++
			}
		}
		if !scene.Objects["ken"].Visible {
			t.Fatal("no outlined speaker")
		}
		byLook[w.crowd.rig(scene.Objects["ken"]).look]++
		for _, look := range f.Crews[i].Looks {
			if byLook[look] != len(crews) {
				t.Fatalf("%s missing look %d: %v", f.Room, look, byLook)
			}
		}
	}
	if capacity.grow(Floor{}) != capacity {
		t.Fatal("releasing the roster shrank the pool")
	}
	w.office = false
	w.sceneMode(Floor{})
	for _, actor := range w.officeNodes().staff[1] {
		if actor.body.Visible || actor.shade.Visible {
			t.Fatal("office crew leaked to campus")
		}
	}
}
