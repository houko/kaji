package city

import (
	"strconv"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestEveryChallengeIsPlayable(t *testing.T) {
	for v := range count {
		for run := 0; run < 40; run++ {
			g := newRound(v)
			switch v {
			case cafe, music:
				wrong := g
				wrong.play((g.pattern[0] + 1) % 3)
				if !wrong.miss {
					t.Fatalf("%d accepted wrong sequence", v)
				}
				for _, key := range g.pattern {
					g.play(key)
				}
			case sky:
				for key, a := range g.angles {
					for i := a; i < 6; i++ {
						g.play(key)
					}
				}
			case garden:
				for mask := 1; mask < 512; mask++ {
					attempt := g
					for i := range g.flowers {
						if mask&(1<<i) != 0 {
							attempt.play(i)
						}
					}
					if attempt.won {
						g = attempt
						break
					}
				}
			case market:
				for a := 0; a < 7; a++ {
					attempt := g
					for i := 0; i < a; i++ {
						attempt.play(0)
					}
					for attempt.coins > 0 && !attempt.miss {
						attempt.play(1)
					}
					if attempt.won {
						g = attempt
						break
					}
				}
			case arcade:
				g.play(0)
				g.play(0)
				if g.progress != 0 {
					t.Fatal("same card counted twice")
				}
				for j, k := range g.pattern {
					if k != g.pattern[0] {
						g.play(j)
						break
					}
				}
				for key := 0; key < 3; key++ {
					for j, k := range g.pattern {
						if k == key {
							g.play(j)
						}
					}
				}
			}
			if !g.won || g.miss {
				t.Fatalf("unsolved %v", g)
			}
			done := g
			g.play(0)
			if g != done {
				t.Fatal("accepted input after win")
			}
		}
	}
}
func TestPassport(t *testing.T) {
	var p passport
	p.Wins[cafe] = 3
	p.Wins[music] = 1
	if p.stamps() != 2 {
		t.Fatal("repeat plays count as new stops")
	}
}
func TestAllEntrances(t *testing.T) {
	for from := range count {
		for to := range count {
			w := arrival(from)
			w.visit(to, true)
			for i := 0; i < 250 && len(w.route) > 0; i++ {
				w.step(1.0/30, 0, 0, false)
				if !accessible(w.pos) {
					t.Fatalf("crossed wall at %v", w.pos)
				}
			}
			if inside(w.pos) != to || w.pos.Sub(to.local(0, 0, -1.65)).Len() > .01 {
				t.Fatalf("route %v to %v failed at %v", from, to, w.pos)
			}
			for _, size := range [][2]float32{{1440, 960}, {390, 844}, {320, 740}} {
				cam := cameraView{w.pos, w.yaw, w.tilt, size[0], size[1]}
				for i := 0; i < keyCount(to); i++ {
					p := keyPoint(to, i)
					x, y, ok := cam.project(to.local(p.X, p.Y, p.Z))
					if !ok || x < 22 || x > size[0]-22 || y < 76 || y > size[1]-60 {
						t.Fatalf("clipped %d key %d at %f %f in %v", to, i, x, y, size)
					}
				}
			}
			w.step(2, 0, 1, false)
			if !accessible(w.pos) || inside(w.pos) != to {
				t.Fatal("passed through counter")
			}
			w.step(1.5, 0, -1, false)
			if inside(w.pos) != street {
				t.Fatal("blocked exit")
			}
		}
	}
}
func TestCollisionAndFreeLook(t *testing.T) {
	w := arrival(cafe)
	w.step(.7, 1, 0, false)
	w.step(3, 0, 1, false)
	if inside(w.pos) != street || w.pos.Z < -facade {
		t.Fatal("passed through glass")
	}
	w = arrival(cafe)
	w.yaw = 1.57
	w.step(1, 0, 1, false)
	if w.pos.X < 4.95 {
		t.Fatal("movement ignored camera")
	}
	w = arrival(arcade)
	w.visit(garden, true)
	w.step(.02, 0, 1, false)
	if len(w.route) > 0 {
		t.Fatal("manual movement did not cancel travel")
	}
	w.visit(market, true)
	w.step(.02, 0, 0, true)
	if inside(w.pos) != market {
		t.Fatal("reduced motion route")
	}
}

func TestDaylightFacadeMaterials(t *testing.T) {
	assets := scenemodel.NewAssets(cityFiles)
	if err := PrepareDayStreet(assets, &sceneformat.EnvironmentDoc{}); err != nil {
		t.Fatal(err)
	}
	model, err := assets.Model(StreetModel)
	if err != nil {
		t.Fatal(err)
	}
	for meshName, finish := range map[string]string{
		"venue_0_mesh":   "glazing_day",
		"venue_2_mesh":   "frame_day",
		"block_0_0_mesh": "tower_day",
		"train_mesh":     "frame",
		"quay_mesh":      "frame",
		"cab0_mesh":      "glazing",
	} {
		found := false
		for _, mesh := range model.Meshes {
			if mesh.Name != meshName {
				continue
			}
			for _, part := range mesh.Primitives {
				if part.Material >= 0 && model.Materials[part.Material].Name == finish {
					found = true
					if finish == "glazing_day" && model.Materials[part.Material].MetallicFactor != 0 {
						t.Error("daytime shop windows have a metallic finish")
					}
				}
			}
		}
		if !found {
			t.Errorf("missing %s on %s", finish, meshName)
		}
	}
}

func TestBuildCity(t *testing.T) {
	for _, night := range []bool{false, true} {
		scene, err := build(night)
		if err != nil {
			t.Fatal(err)
		}
		env := scene.Environment
		if night {
			if env.Ambient.Intensity >= .1 || env.IBLIntensity >= .4 {
				t.Fatal("daylight leaked into the night street")
			}
		} else if env.Ambient.Intensity < .3 || env.IBLIntensity < 1 {
			t.Fatal("insufficient daylight on shaded storefronts")
		}
		if env.SkyCubemap == nil || env.IBLPrefilter == nil || env.IBLIntensity <= 0 || !env.HasSSAO {
			t.Fatal("missing reflected environment or ambient occlusion")
		}
		scans := map[uint32]bool{}
		tinted := map[string]bool{"zelkova_mesh": false, "garden_seat_mesh": false, "commuter0_mesh": false}
		for _, d := range scene.Drawables {
			for _, part := range d.Parts {
				if _, ok := tinted[d.Node.Name]; ok {
					for _, color := range part.VertexColors {
						if color != part.VertexColors[0] {
							tinted[d.Node.Name] = true
							break
						}
					}
				}
				mat := part.Material
				if mat.BaseColorTexture != nil && mat.NormalTexture != nil && mat.MetallicRoughnessTexture != nil && len(part.Mesh.Tangents) > 0 {
					scans[part.MaterialID] = true
				}
			}
		}
		if len(scans) < 5 {
			t.Fatalf("only %d complete PBR materials", len(scans))
		}
		for name, ok := range tinted {
			if !ok {
				t.Errorf("%s lost its vertex colors", name)
			}
		}
		root := scene.Objects["waterfront"]
		if rail := root.FindByName("viaduct"); rail == nil || !rail.Visible || !scene.train.Visible {
			t.Fatal("missing elevated railway in standalone city")
		}
		for v := range count {
			for _, prefix := range []string{"venue_", "room_"} {
				n := root.FindByName(prefix + strconv.Itoa(int(v)))
				if n == nil || n.Local.Pos.Sub(v.local(0, 0, 0)).Len() > .01 {
					t.Fatalf("missing or misaligned %s%d", prefix, v)
				}
			}
		}
		animate(scene, 0, vec{})
		train := scene.train.Local.Pos
		left, right := scene.people[0].knee[0].Local.Rot, scene.people[0].knee[1].Local.Rot
		body := scene.people[0].body.Local.Pos
		animate(scene, 1, vec{})
		if train == scene.train.Local.Pos || body == scene.people[0].body.Local.Pos || (left == scene.people[0].knee[0].Local.Rot && right == scene.people[0].knee[1].Local.Rot) {
			t.Fatal("stationary train or pedestrian")
		}
		for _, cab := range scene.cabins {
			if abs(cab.Local.Pos.Sub(scene.wheel.Local.Pos).Len()-9) > .001 || cab.Local.Rot.X != 0 {
				t.Fatal("detached or tilted cabin")
			}
		}
		if len(scene.Drawables) < 100 || len(scene.Lights) != 7 {
			t.Fatal("missing district geometry or light")
		}
	}
}

func TestDayNightMaterialIsolation(t *testing.T) {
	day, err := build(false)
	if err != nil {
		t.Fatal(err)
	}
	night, err := build(true)
	if err != nil {
		t.Fatal(err)
	}
	day2, err := build(false)
	if err != nil {
		t.Fatal(err)
	}
	hasEmissive := func(s *district) int {
		n := 0
		for _, d := range s.Drawables {
			for _, p := range d.Parts {
				if p.Material.Emissive != (vec{}) {
					n++
				}
			}
		}
		return n
	}
	if n := hasEmissive(night); n == 0 {
		t.Fatal("night scene missing emissive lit/lamp materials")
	}
	if hasEmissive(day) != hasEmissive(day2) {
		t.Fatalf("day emissive count drifted across night build: %d vs %d", hasEmissive(day), hasEmissive(day2))
	}
}

func TestStreetClearance(t *testing.T) {
	for _, p := range []vec{{X: 6.5, Z: -4.4}, {X: -16, Z: 4.02}, {X: -6.5, Z: 6.9}, {X: 2, Z: -9.4}} {
		if accessible(p) {
			t.Fatalf("walkable fixture at %v", p)
		}
	}
	for _, p := range []vec{{X: -5.4, Z: 5.45}, {X: 4, Z: -4.2}, {X: 19, Z: 5.7}, {X: 2.33, Z: -10.4}, {X: 12.8, Z: 7.6}} {
		for v := range count {
			w := walker{pos: p}
			w.visit(v, true)
			for i := 0; i < 250 && len(w.route) > 0; i++ {
				w.step(1.0/30, 0, 0, false)
			}
			if w.pos.Sub(v.local(0, 0, -1.65)).Len() > .01 {
				t.Fatalf("from %v to %v stuck at %v", p, v, w.pos)
			}
		}
	}
}

func TestWalkFromCampusToStreetStops(t *testing.T) {
	for _, offset := range []float32{-2.3, -.8, 0, .8, 2.3} {
		for v := range count {
			w := Crossing{Offset: offset}.walker()
			w.visit(v, false)
			for i := 0; i < 180 && len(w.route) > 0; i++ {
				w.step(1.0/30, 0, 0, false)
				if atCampus(w.pos) {
					t.Fatalf("offset %v to %v crossed back into campus at %v", offset, v, w.pos)
				}
			}
			if len(w.route) != 0 || w.facing() != v || w.pos.Sub(v.local(0, 0, 2.45)).Len() > .01 {
				t.Fatalf("offset %v to %v stopped at %v facing %v", offset, v, w.pos, w.facing())
			}
		}
	}
}

func TestWalkBackToCampus(t *testing.T) {
	for _, dt := range []float32{1.0 / 60, 1.0 / 30, .07, .12, .25} {
		w := walker{pos: vec{X: -StreetLimit + .2, Z: -.8}}
		if atCampus(w.pos) {
			t.Fatal("street arrival would send the player straight back")
		}
		for range 10 {
			w.slide(vec{X: -5 * dt})
		}
		if !atCampus(w.pos) {
			t.Fatalf("missed campus at %v with dt=%v", w.pos, dt)
		}
		if atCampus(vec{X: w.pos.X, Z: 5}) {
			t.Fatal("sidewalk outside crossing became an exit")
		}
	}
}
