package city

import "testing"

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
func TestBuildCity(t *testing.T) {
	for _, night := range []bool{false, true} {
		scene, err := build(night)
		if err != nil {
			t.Fatal(err)
		}
		animate(scene, 1, vec{})
		if len(scene.Drawables) < 100 || len(scene.Lights) != 7 {
			t.Fatal("missing district geometry or light")
		}
	}
}
