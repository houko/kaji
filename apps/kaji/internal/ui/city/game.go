// Package city is a walkable two-block district with six playable venues.
package city

import (
	"math"
	"math/rand/v2"
)

type venue int

const (
	garden venue = iota
	cafe
	arcade
	market
	music
	sky
	count
	street  venue = -1
	transit venue = -2
)

const (
	pitch = 320
	north = 344
	south = 636
)

type point struct{ x, y float32 }

func (v venue) door() point {
	return point{float32(v%3-1) * pitch, north + float32(v/3)*(south-north)}
}

func (p point) closest() venue {
	v := min(2, max(0, venue(math.Round(float64(p.x)/pitch))+1))
	if p.y > (north+south)/2 {
		v += 3
	}
	return v
}

type walk struct {
	point
	route []point
	enter venue
}

func (w *walk) goTo(dest point, enter venue) {
	w.route = nil
	w.enter = enter
	// A crossing in progress must finish on a sidewalk, even when redirected.
	if w.y != dest.y {
		x := w.x
		if w.y == north || w.y == south {
			mid := (dest.x + w.x) * .5
			x = float32(math.Floor(float64(mid)/pitch)+.5) * pitch
			w.route = append(w.route, point{x, w.y})
		}
		w.route = append(w.route, point{x, dest.y})
	}
	w.route = append(w.route, dest)
}

func (w *walk) step(distance, axis float32, reduced bool) venue {
	if axis != 0 && (w.y == north || w.y == south) {
		w.route = nil
		w.enter = street
		w.x = max(-448, min(448, w.x+axis*distance))
	}
	for len(w.route) > 0 {
		dst := w.route[0]
		dx, dy := dst.x-w.x, dst.y-w.y
		length := float32(math.Hypot(float64(dx), float64(dy)))
		if !reduced && length > distance {
			w.x += dx * distance / length
			w.y += dy * distance / length
			return street
		}
		distance -= length
		w.point = dst
		w.route = w.route[1:]
	}
	v := w.enter
	w.enter = street
	return v
}

type passport struct {
	Wins [count]int
}

func (p passport) stamps() int {
	n := 0
	for _, score := range p.Wins {
		if score > 0 {
			n++
		}
	}
	return n
}

type round struct {
	place         venue
	pattern       [6]int
	progress      int
	first, second int
	matched       [6]bool
	flowers       [9]bool
	angles        [3]int
	coins         int
	won, miss     bool
}

func newRound(v venue) round {
	g := round{place: v, first: -1, second: -1}
	switch v {
	case cafe:
		copy(g.pattern[:], rand.Perm(3))
	case music:
		for i := range g.pattern {
			g.pattern[i] = rand.IntN(5)
		}
	case garden:
		for i := range g.flowers {
			g.flowers[i] = true
		}
		for _, i := range rand.Perm(9)[:3] {
			g.water(i)
		}
	case market:
		g.coins = 11 + rand.IntN(10)
	case arcade:
		g.pattern = [6]int{0, 0, 1, 1, 2, 2}
		rand.Shuffle(6, func(i, j int) { g.pattern[i], g.pattern[j] = g.pattern[j], g.pattern[i] })
	case sky:
		for i := range g.angles {
			g.angles[i] = 1 + rand.IntN(5)
		}
	}
	return g
}

func (g *round) water(i int) {
	for j := range g.flowers {
		if (j/3 == i/3 && (j == i-1 || j == i+1)) || j == i || j == i-3 || j == i+3 {
			g.flowers[j] = !g.flowers[j]
		}
	}
}

var prices = [...]int{3, 5, 7}

func (g *round) play(i int) {
	if g.won || g.miss {
		return
	}
	switch g.place {
	case cafe, music:
		if g.pattern[g.progress] != i {
			g.miss = true
			return
		}
		g.progress++
		g.won = g.progress == 6 || (g.place == cafe && g.progress == 3)
	case garden:
		g.water(i)
		g.won = true
		for _, open := range g.flowers {
			g.won = g.won && open
		}
	case arcade:
		if g.matched[i] {
			return
		}
		if g.second != -1 {
			g.first, g.second = -1, -1
		}
		if g.first == -1 {
			g.first = i
			return
		}
		if i == g.first {
			return
		}
		g.second = i
		if g.pattern[g.first] == g.pattern[i] {
			g.matched[i], g.matched[g.first] = true, true
			g.first, g.second = -1, -1
			g.progress++
			g.won = g.progress == 3
		}
	case market:
		g.coins -= prices[i]
		g.won = g.coins == 0
		g.miss = g.coins < 3 && !g.won
	case sky:
		g.angles[i] = (g.angles[i] + 1) % 6
		g.won = g.angles == [3]int{}
	}
}
