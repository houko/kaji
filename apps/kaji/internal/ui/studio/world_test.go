package studio

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func TestSkyportCast(t *testing.T) {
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
	textures, shaded := map[string]bool{}, map[string]bool{}
	for _, d := range scene.Drawables {
		for _, p := range d.Parts {
			m := p.Material
			if m.BaseColorTexture != nil && m.Unlit {
				textures[d.Object] = true
				if d.Object == "garden" && (m.AlphaMode != render3d.AlphaMask || !m.DoubleSided) {
					t.Error("canopy must have a cutout silhouette on both sides")
				}
			}
			if m.Shading == scenemodel.MaterialToon && m.HasOutline() {
				shaded[d.Object] = true
			}
		}
	}
	if !textures["garden"] {
		t.Fatal("missing cherry blossom texture")
	}
	if !textures["horizon"] {
		t.Fatal("missing sky panorama")
	}
	for _, id := range []string{"ceo", "mira", "ken", "luna", "hire1", "hire2", "hire3"} {
		if !shaded[id] || !textures[id] {
			t.Errorf("%s: missing cel material or face texture", id)
		}
		root := scene.Objects[id]
		for _, joint := range []string{"head", "mantle", "armL", "armR", "cuffL", "cuffR", "legL", "legR", "bootL", "bootR", "sashL", "sashR"} {
			if root.FindByName(joint) == nil {
				t.Errorf("%s: missing %s", id, joint)
			}
		}
	}
	w := world{built: scene}
	w.enter("plaza")
	pet := scene.Objects["spirit"]
	if pet.FindByName("wingL") == nil || pet.FindByName("wingR") == nil {
		t.Fatal("missing articulated wings")
	}
	w.pose(Floor{Room: "plaza", Spirit: true, Names: [4]string{"Mira", "Ken", "Luna"}})
	if !pet.Visible {
		t.Fatal("the companion must follow the player")
	}
	if !scene.Objects["mira"].Visible || !scene.Objects["ken"].Visible || !scene.Objects["luna"].Visible || scene.Objects["hire1"].Visible || scene.Objects["hire2"].Visible {
		t.Fatal("plaza labels must match the three guides")
	}
	w.focus, w.closeup = 1, 1
	w.pose(Floor{Room: "plaza", Spirit: true, Closeup: true, Names: [4]string{"Mira", "Ken", "Luna"}})
	if pet.Visible {
		t.Fatal("the companion obscures the dialogue")
	}
	if !scene.Objects["ken"].Visible || scene.Objects["mira"].Visible || scene.Objects["ceo"].Visible || scene.Objects["shade1"].Visible {
		t.Fatal("the dialogue must isolate the speaker and their shadow")
	}
	w.closeup = 0
	w.pose(Floor{Room: "archive", Names: [4]string{"Ken", "one", "two", "three"}})
	if scene.Objects["mira"].Visible || !scene.Objects["ken"].Visible || scene.Objects["luna"].Visible || !scene.Objects["hire1"].Visible || !scene.Objects["hire2"].Visible || !scene.Objects["hire3"].Visible {
		t.Fatal("changing districts left the wrong cast on stage")
	}
}

func TestOfficeLayout(t *testing.T) {
	// Campus districts keep the original terrace coordinates.
	w := world{keys: input.NewActions()}
	w.enter("archive")
	if w.player != (vec{X: -.6, Z: 3}) || w.spot(0) != positions[0] || w.orbit != 0 {
		t.Fatalf("campus stage moved: %v %v %v", w.player, w.spot(0), w.orbit)
	}
	for _, room := range officeRooms {
		fr, _ := officeFrame(room)
		door := fr.at(vec{X: -.6, Z: 8})
		if officeRoom(door) != room {
			t.Errorf("%s: doorway lies in the %s sector", room, officeRoom(door))
		}
		if door.Len() > officeReach || door.Len() < officeEnter {
			t.Errorf("%s: doorway at radius %.2f", room, door.Len())
		}
		for i := range positions {
			if r := fr.at(positions[i].Add(vec{Z: 5})).Len(); r <= officeReach {
				t.Errorf("%s: the player can walk into cast member %d", room, i)
			}
		}
	}
	var arrived []string
	f := Floor{Room: "security", Office: true}
	w = world{keys: input.NewActions(), office: true, arrive: func(room string) { arrived = append(arrived, room); f.Room = room }}
	w.enter("lobby")
	if lobby, _ := officeFrame("lobby"); w.player.Z < 0 || w.orbit != lobby.yaw {
		t.Fatalf("reception must be in the south facing its set: %v %v", w.player, w.orbit)
	}
	for i := 0; i < 240 && (i == 0 || w.travel); i++ {
		w.step(1.0/60, f, func(int) {})
	}
	sec, _ := officeFrame("security")
	if w.travel || w.player.Sub(sec.at(vec{X: -.6, Z: 8})).Len() > .01 || w.orbit != sec.yaw || len(arrived) != 0 {
		t.Fatalf("the trip to security did not finish facing its set: %v %v %v", w.player, w.orbit, arrived)
	}
	// Walking on into the next room's sector selects it.
	ops, _ := officeFrame("ops")
	w.target = ops.at(vec{Z: 8})
	for i := 0; i < 240 && (i == 0 || w.walking); i++ {
		w.step(1.0/60, f, func(int) {})
	}
	if w.room != "ops" || len(arrived) != 1 || arrived[0] != "ops" {
		t.Fatalf("walking into operations did not select it: %s %v", w.room, arrived)
	}
}
