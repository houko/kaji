package studio

import (
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// Every company type's programs keep the slot's movie sheet or panned image, so they animate on the same UV path.
func TestMovingDisplays(t *testing.T) {
	for _, company := range protocol.StudioKinds {
		for _, kind := range []string{"audio", "play", "engineering", "design", "lobby", "wall3", "meeting", "marketing", "lineup"} {
			tex := workstationDisplay(company, kind, nil)
			mat := scenemodel.Material{BaseColorTexture: tex}
			for i := range movieFrames {
				prev := mat.UVTransform
				setDisplayFrame(&mat, 0, (float32(i)+.1)/60)
				uv := mat.UVTransform
				if uv == prev {
					t.Fatalf("%s %s stalled at %d", company, kind, i)
				}
				for axis := range 2 {
					if uv.Offset[axis] < 0 || uv.Offset[axis]+uv.Scale[axis] > 1.00001 {
						t.Fatalf("%s %s sampled outside display at %d", company, kind, i)
					}
				}
			}
		}
	}
}

func TestStatusPanelsFollowData(t *testing.T) {
	for _, company := range protocol.StudioKinds {
		for _, kind := range []string{"data", "build", "milestones", "wall0", "wall1", "wall2"} {
			testStatusPanel(t, company, kind)
		}
	}
}

func testStatusPanel(t *testing.T, company, kind string) {
	t.Helper()
	mat := scenemodel.Material{BaseColorTexture: workstationDisplay(company, kind, nil)}
	setDisplayFrame(&mat, 0, 0)
	idle := mat.UVTransform
	setDisplayFrame(&mat, 0, 3.5)
	if mat.UVTransform != idle {
		t.Fatalf("%s %s flipped without a status change", company, kind)
	}
	setDisplayFrame(&mat, 2, 3.5)
	if mat.UVTransform.Offset[1] != float32(2)/float32(atlasRows(kind)) {
		t.Fatalf("%s %s missed status update", company, kind)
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
	if err := fitStorey(scene, &research, ""); err != nil {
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

func TestProductionWallScope(t *testing.T) {
	a := Crew{Room: "engineering", Job: "same", Report: ScreenReport{Number: 15, Tasks: 3, Integrated: 1, Running: 1, Blocked: 1, Source: "terminal", Output: TerminalExcerpt("private"), Check: "FAILED", Revision: "1234"}}
	b := a
	b.Room = "meeting"
	a.Workload = Workload{Tasks: 3, Integrated: 1, Running: 1, Blocked: 1}
	c := Crew{Room: "design", Job: "other", Workload: Workload{Tasks: 2, Integrated: 2}, Report: ScreenReport{Tasks: 2, Integrated: 2}}
	f := Floor{Upper: true, Crews: &[12]Crew{a, b, c}, Accepted: [4]bool{true, false, true, false}}
	got, approved := f.productionTotals()
	if got != (ScreenReport{Tasks: 5, Integrated: 3, Running: 1, Blocked: 1}) || approved != "2 / 4" {
		t.Fatalf("unexpected production figures %+v %s", got, approved)
	}
	f.Crews = nil
	if cleared, _ := f.productionTotals(); cleared != (ScreenReport{}) {
		t.Fatal("retained previous workspace")
	}
	w := officeWorld("lobby")
	w.upper = true
	w.built = buildStudio(t)
	if err := fitStorey(w.built, &research, ""); err != nil {
		t.Fatal(err)
	}
	s := w.officeNodes()
	s.separateDisplays(w.built)
	if s.feeds["@production"] == nil || s.feeds["lobby"] == nil {
		t.Fatal("the production and build panels must have independent reports")
	}
	for _, room := range research.Rooms {
		if room.ID == "lobby" || room.ID == "lounge" {
			continue
		}
		if s.feeds["@"+room.ID] == nil || protocol.StudioDiscipline(protocol.StudioKindGame, room.ID, 1) == "" {
			t.Fatalf("missing room report for %s", room.ID)
		}
	}
}
