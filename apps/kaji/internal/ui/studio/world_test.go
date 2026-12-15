package studio

import (
	"testing"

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
