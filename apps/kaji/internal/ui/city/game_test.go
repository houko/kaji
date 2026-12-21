package city

import "testing"

func TestDoorRoutes(t *testing.T) {
	for _, size := range []point{{1440, 960}, {390, 844}, {844, 390}} {
		for from := range count {
			for to := range count {
				w := walk{point: from.door(), enter: street}
				cam := follow(size.x, size.y, w.point)
				door := to.door()
				cam.tap(&w, door.x*cam.scale+cam.x, (door.y-64)*cam.scale+cam.y)
				for i := 0; i < 150; i++ {
					opened := w.step(13, 0, false)
					if w.y != north && w.y != south && int(w.x+480)%pitch != 0 {
						t.Fatalf("crossing outside intersection: %v", w.point)
					}
					if opened != street {
						if opened != to || w.point != door || w.step(1, 0, false) != street {
							t.Fatalf("from %v to %v opened %v at %v", from, to, opened, w.point)
						}
						break
					}
					if i == 149 {
						t.Fatalf("never reached %v from %v", to, from)
					}
				}
			}
		}
	}
}

func TestRedirect(t *testing.T) {
	w := walk{point: cafe.door(), enter: street}
	w.goTo(music.door(), music)
	w.step(220, 0, false)
	if w.y == north {
		t.Fatal("never stepped onto crossing")
	}
	w.goTo(arcade.door(), arcade)
	if v := w.step(1, 0, true); v != arcade || w.point != arcade.door() {
		t.Fatalf("redirect arrived at %v, %v", v, w)
	}
	w.goTo(garden.door(), garden)
	w.step(10, -1, false)
	if len(w.route) != 0 || w.enter != street {
		t.Fatal("manual walk did not cancel automatic route")
	}
}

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

func TestOuterCrossings(t *testing.T) {
	for _, v := range []venue{garden, arcade, market, sky} {
		w := walk{point: v.door(), enter: street}
		to := (v + 3) % count
		w.goTo(to.door(), to)
		for len(w.route) > 0 {
			w.step(10, 0, false)
			if near := w.closest(); near != v && near != to {
				t.Fatalf("invalid nearby door %d at %v", near, w.point)
			}
		}
	}
}
