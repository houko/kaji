package studio

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func TestMovingDisplays(t *testing.T) {
	for _, kind := range []string{"audio", "play", "engineering", "design", "lobby", "data", "build", "milestones", "wall3", "meeting", "marketing", "lineup"} {
		tex := workstationDisplay(kind, nil)
		mat := scenemodel.Material{BaseColorTexture: tex}
		setDisplayFrame(&mat, 0, 0, 0)
		start := mat.UVTransform
		setDisplayFrame(&mat, 0, 1.47, 0)
		if mat.UVTransform == start {
			t.Errorf("%s did not advance", kind)
		}
		setDisplayFrame(&mat, 0, .32, 30)
		if mat.UVTransform != start {
			t.Errorf("%s did not throttle", kind)
		}
	}
}

func TestScreenScope(t *testing.T) {
	report := ScreenReport{Number: 84, Source: "TERMINAL", Output: TerminalExcerpt("one\ntwo")}
	f := Floor{Room: "ops", FirstPerson: true, Crews: &[12]Crew{{Room: "ops", Report: report}}}
	if r, _ := f.reportFor("ops"); r != report {
		t.Fatal("missing local output")
	}
	if r, _ := f.reportFor("lobby"); r.Number != 84 || r.Output != [4]string{} {
		t.Fatal("lobby must show aggregate data only")
	}
	f.Room = "data"
	if r, _ := f.reportFor("ops"); r.Output != [4]string{} {
		t.Fatal("left room with private output still visible")
	}
	f.Room = "ops"
	f.FirstPerson = false
	if r, _ := f.reportFor("ops"); r.Output != [4]string{} {
		t.Fatal("third person exposed output")
	}
	f.Crews = nil
	if r, phase := f.reportFor("ops"); r != (ScreenReport{}) || phase != "" {
		t.Fatal("old workspace data retained")
	}
}

func TestIndependentMonitorPrograms(t *testing.T) {
	scene := buildStudio(t)
	if err := fitStorey(scene, &research); err != nil {
		t.Fatal(err)
	}
	bindings := map[uint32]string{}
	found := false
	for _, d := range scene.Drawables {
		for _, p := range d.Parts {
			tex := p.Material.BaseColorTexture
			if tex == nil {
				continue
			}
			if tex.Name == "studio-marketing" {
				found = true
			}
			if tex.Name != "studio-marketing" && tex.Name != "studio-product" && tex.Name != "studio-design" {
				continue
			}
			if other, ok := bindings[p.MaterialID]; ok && other != tex.Name {
				t.Fatalf("shared monitor material %d between %s and %s", p.MaterialID, other, tex.Name)
			}
			bindings[p.MaterialID] = tex.Name
		}
	}
	if !found {
		t.Fatal("turntable missing from animation desks")
	}
}
