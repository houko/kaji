package city

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"math"
)

type vec = math3d.Vec3

const (
	StreetLimit = 22
	maxStep     = .12
	pitch       = 13
	facade      = 8
	eye         = 1.68
	counter     = 5.2
)

func sin(x float32) float32 { return float32(math.Sin(float64(x))) }
func cos(x float32) float32 { return float32(math.Cos(float64(x))) }
func abs(x float32) float32 { return max(x, -x) }
func (v venue) side() float32 {
	if v >= market {
		return -1
	}
	return 1
}
func (v venue) local(x, y, z float32) vec {
	return vec{X: float32(v%3-1)*pitch + v.side()*x, Y: y, Z: v.side() * (z - facade)}
}

func nearest(p vec) venue {
	v := venue(1)
	if p.X <= -6.5 {
		v = 0
	} else if p.X >= 6.5 {
		v = 2
	}
	if p.Z > 0 {
		v += 3
	}
	return v
}

func inside(p vec) venue {
	if abs(p.Z) > facade {
		return nearest(p)
	}
	return street
}

var curbX = [7]float32{3, 6, 6.5, 10, 16, 19.4, 20}

// The doorway narrows the navigable floor before the front wall. The counter, display windows and back wall stay outside the walkable area.
func accessible(p vec) bool {
	ax := abs(p.X)
	if ax > StreetLimit {
		return false
	}
	az := abs(p.Z)
	z := az - facade
	// Keep the curb furniture in a single strip with gaps at each crossing.
	if az >= 3.66 && az <= 4.78 {
		for _, x := range curbX {
			if abs(ax-x) < .36 {
				return false
			}
		}
	}
	if z < -1.62 {
		return true
	}
	var cx float32
	if p.X <= -6.5 {
		cx = -pitch
	} else if p.X >= 6.5 {
		cx = pitch
	}
	dx := abs(p.X - cx)
	if z <= 2.12 {
		return dx < 1.12
	}
	return dx < 2.85 && z < counter-.85
}

// The last legal step can finish just short of the curb when a long frame is subdivided.
func atCampus(p vec) bool {
	return p.X <= -StreetLimit+maxStep && abs(p.Z) < 2.4
}

// Crossing is measured in the plaza frame. Keep the same heading across the quarter turn, even when walking backwards.
type Crossing struct{ Offset, Orbit float32 }

func (c Crossing) walker() walker {
	return walker{pos: vec{X: -StreetLimit + .2, Z: c.Offset}, yaw: math.Pi/2 - c.Orbit, tilt: .06, goal: street}
}
func (w walker) crossing() Crossing {
	return Crossing{Offset: w.pos.Z, Orbit: math.Pi/2 - w.yaw}
}

type walker struct {
	pos       vec
	yaw, tilt float32
	route     []vec
	routeBuf  [6]vec
	goal      venue
}

func arrival(v venue) walker {
	yaw := float32(0)
	if v.side() < 0 {
		yaw = math.Pi
	}
	return walker{pos: v.local(0, 0, 5.5), yaw: yaw, goal: street}
}

func (w walker) camera(aspect float32) *scene3d.Camera {
	pos := w.pos.Add(vec{Y: eye})
	cam := scene3d.NewPerspectiveCamera(pos, min(1.58, 1.07+max(0, 1-aspect)*.89), aspect, .045, 155)
	cam.LookAt(pos.Add(vec{X: sin(w.yaw) * cos(w.tilt), Y: sin(w.tilt), Z: -cos(w.yaw) * cos(w.tilt)}), vec{Y: 1})
	return cam
}

func (w *walker) cancel() {
	w.goal = street
	w.route = w.route[:0]
}
func (w *walker) visit(v venue, enter bool) {
	w.cancel()
	w.route = w.routeBuf[:0]
	pos := w.pos
	// Leave the display cases through the doorway before approaching a different venue.
	if abs(pos.Z) > facade+2.12 {
		w.route = append(w.route, nearest(pos).local(0, 0, -2.32))
	}
	if inside(pos) != v || !enter {
		if abs(pos.Z) >= facade-1.62 {
			pos = nearest(pos).local(0, 0, 2.45)
			w.route = append(w.route, pos)
		}
		if abs(pos.Z) >= 3.66 {
			// Approach the crossing along the sidewalk, clear of bollards on both sides.
			lane := nearest(pos).local(0, 0, 2.45)
			if abs(pos.Z) <= 4.78 {
				w.route = append(w.route, vec{X: pos.X, Z: lane.Z})
			}
			x := v.local(0, 0, 0).X
			w.route = append(w.route, vec{X: x + max(-1.6, min(1.6, pos.X-x)), Z: lane.Z})
		} else {
			w.route = append(w.route, vec{X: v.local(0, 0, 0).X, Z: pos.Z})
		}
		w.route = append(w.route, v.local(0, 0, 2.45))
	}
	if enter {
		w.route = append(w.route, v.local(0, 0, -1.65))
	}
	w.goal = v
}

// A bounded substep prevents a fast diagonal or a long frame from tunneling through walls.
func (w *walker) slide(delta vec) {
	n := max(1, int(math.Ceil(float64(delta.Len())/.12)))
	invN := 1 / float32(n)
	dx, dz := delta.X*invN, delta.Z*invN
	for range n {
		if dx != 0 {
			x := vec{X: w.pos.X + dx, Y: w.pos.Y, Z: w.pos.Z}
			if accessible(x) {
				w.pos = x
			}
		}
		if dz != 0 {
			z := vec{X: w.pos.X, Y: w.pos.Y, Z: w.pos.Z + dz}
			if accessible(z) {
				w.pos = z
			}
		}
	}
}

func (w *walker) step(dt, dx, dz float32, reduced bool) {
	if dx != 0 || dz != 0 {
		w.cancel()
		d := vec{X: dx*cos(w.yaw) + dz*sin(w.yaw), Z: dx*sin(w.yaw) - dz*cos(w.yaw)}
		w.slide(d.Scale(dt * 5 / max(1, d.Len())))
		return
	}
	if len(w.route) == 0 {
		return
	}
	if w.goal != street {
		target := arrival(w.goal).yaw
		diff := target - w.yaw
		if diff > math.Pi || diff < -math.Pi {
			diff = float32(math.Remainder(float64(diff), 2*math.Pi))
		}
		mix := min(1, dt*8)
		if reduced {
			mix = 1
		}
		w.yaw += diff * mix
		w.tilt *= 1 - mix
	}
	dist := dt * 9
	for len(w.route) > 0 {
		to := w.route[0]
		d := to.Sub(w.pos)
		dLen := d.Len()
		if !reduced && dLen > dist {
			d = d.Scale(dist / dLen)
			dLen = dist
		}
		old := w.pos
		w.slide(d)
		if w.pos.Sub(to).LenSq() > .01*.01 {
			if w.pos.Sub(old).LenSq() < .0001*.0001 {
				w.cancel()
			}
			return
		}
		w.pos = to
		dist -= dLen
		w.route = w.route[1:]
		if dist <= .0001 && !reduced && len(w.route) > 0 {
			return
		}
	}
	if w.goal != street {
		w.yaw = arrival(w.goal).yaw
		w.tilt = 0
	}
	w.cancel()
}

func (w *walker) ground(ray math3d.Ray) {
	if ray.Dir.Y >= -.01 {
		return
	}
	dst := ray.At(-ray.Origin.Y / ray.Dir.Y)
	dst.Y = 0
	dst.X = max(-StreetLimit, min(StreetLimit, dst.X))
	dst.Z = max(-12.3, min(12.3, dst.Z))
	w.cancel()
	w.routeBuf[0] = dst
	w.route = w.routeBuf[:1]
}

func (w walker) facing() venue {
	if v := inside(w.pos); v != street {
		return v
	}
	if w.goal != street {
		return w.goal
	}
	if abs(cos(w.yaw)) < .18 {
		return nearest(w.pos)
	}
	sign := float32(1)
	if cos(w.yaw) < 0 {
		sign = -1
	}
	distance := (w.pos.Z + sign*facade) / cos(w.yaw)
	return nearest(vec{X: w.pos.X + sin(w.yaw)*distance, Z: -sign * facade})
}
