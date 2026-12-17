package studio

import (
	"math"
	"strings"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
)

type seatUse struct {
	room    string
	slot    int
	sitting bool
}

type objectView struct {
	center, eye vec
}

func (w *world) leaveObject() {
	w.seatUse = nil
	w.objectView = nil
}

func (w *world) sitting() bool { return w.seatUse != nil && w.seatUse.sitting }

func (w *world) seatTaken(f Floor) bool {
	seat := w.seatUse
	if seat == nil {
		return false
	}
	if seat.room == f.Room {
		return f.Names[seat.slot] != ""
	}
	if crew, ok := f.crewFor(seat.room); ok {
		return crew.Names[seat.slot] != ""
	}
	return false
}

func (w *world) useChair(room string, hit vec, f Floor) bool {
	r, ok := layoutRoom(room)
	if !ok {
		return false
	}
	best := float32(.85)
	slot := -1
	hit.Y = 0
	for i, s := range r.Seats {
		if dist := r.at(s.Pos).Sub(hit).Len(); dist < best {
			slot, best = i, dist
		}
	}
	if slot < 0 {
		return false
	}
	w.seatUse = &seatUse{room: room, slot: slot}
	if w.seatTaken(f) {
		w.leaveObject()
		if w.room != room {
			w.walkInto(room)
		} else {
			w.approach(slot)
		}
		return true
	}
	if w.room != room {
		w.room = room
		if w.arrive != nil {
			w.arrive(room)
		}
	}
	w.pending = -1
	w.travel = true
	w.routeTo(r, r.at(r.Seats[slot].Approach))
	return true
}

// Keep the collision body at the walkable approach point and only pose the player in the chair.
func (w *world) sitDown(f Floor) {
	a := w.seatUse
	if a == nil {
		return
	}
	r, ok := layoutRoom(a.room)
	if !ok || w.room != a.room || w.seatTaken(f) || w.player.Sub(r.at(r.Seats[a.slot].Approach)).Len() > .08 {
		w.seatUse = nil
		return
	}
	a.sitting = true
	w.strideMix = 0
	w.yaw = r.Seats[a.slot].Yaw
	if f.FirstPerson {
		w.orbit = wrap(w.yaw + math.Pi)
	}
}

func (w *world) seatPosition() vec {
	r, _ := layoutRoom(w.seatUse.room)
	return r.at(r.Seats[w.seatUse.slot].Pos)
}

// A click tests visible triangles only. Keep the original ray parameter when moving into model space.
func (w *world) useObject(ray math3d.Ray, f Floor) bool {
	if w.built == nil || f.Lift != 0 || f.Closeup || f.Menu {
		return false
	}
	limit := float32(110)
	if f.FirstPerson {
		limit = 6
	}
	var picked *scene3d.Node
	var room, kind string
	for _, d := range w.built.Drawables {
		id, ok := officeRoom(d.Object)
		if !ok || !d.Node.EffectiveVisible() || strings.HasPrefix(d.Node.Name, "detail_") {
			continue
		}
		near, _, hit := ray.IntersectAABB(d.Node.WorldBounds())
		if !hit || near >= limit {
			continue
		}
		mat, ok := d.Node.WorldMatrix().Inverse()
		if !ok {
			continue
		}
		local := math3d.Ray{Origin: mat.TransformPoint(ray.Origin), Dir: mat.TransformDir(ray.Dir)}
		for _, p := range d.Parts {
			mesh := p.Mesh
			if _, _, ok := local.IntersectAABB(mesh.Bounds()); !ok {
				continue
			}
			for j := 0; j+2 < len(mesh.Indices); j += 3 {
				ix := mesh.Indices[j : j+3]
				t, _, _, hit := local.IntersectTriangle(mesh.Positions[ix[0]], mesh.Positions[ix[1]], mesh.Positions[ix[2]])
				if !hit || t < .035 || t >= limit {
					continue
				}
				limit, picked, room, kind = t, d.Node, id, ""
				switch {
				case strings.HasPrefix(d.Object, "prop_"):
					kind = d.Node.Name
				case strings.HasPrefix(d.Node.Name, "guide-"), strings.HasPrefix(d.Node.Name, "party-"), d.Node.Name == "YLDM":
					kind = "art"
				case strings.HasPrefix(d.Node.Name, "decor.") && d.Node.Local.Pos.Y > 1:
					kind = "board"
				case d.Node.Name == "screen", d.Node.Name == "vellum":
					kind = "monitor"
				case id == "floor" && strings.HasPrefix(d.Node.Name, "atrium"):
					kind = "board"
				}
			}
		}
	}
	if picked == nil || kind == "" {
		return false
	}
	switch {
	case kind == "chair" || kind == "sofa" || kind == "sofa_long":
		if w.useChair(room, ray.At(limit), f) {
			return true
		}
	case strings.HasPrefix(kind, "monitor") || kind == "screen" || kind == "strip" || kind == "rack":
		if room == "floor" && w.inspect != nil {
			w.inspect(CEOOffice)
			return true
		}
		if room != "floor" {
			if room == w.room && w.inspect != nil {
				w.inspect(Department)
			} else {
				w.walkInto(room)
			}
			return true
		}
	case kind == "board" || kind == "round_table" || kind == "shelf_books":
		if w.inspect != nil {
			w.inspect(ProjectBoard)
			return true
		}
	}
	// Inspect artwork, plants and props from the side that was clicked.
	bounds := picked.WorldBounds()
	center := bounds.Center()
	distance := max(.48, bounds.Size().Len()*.94)
	dir := ray.Origin.Sub(center).Norm()
	if kind == "art" {
		dir = vec{Z: 1}
		if bounds.Size().X < bounds.Size().Z {
			dir = vec{X: 1}
		}
		if dir.Dot(ray.Origin.Sub(center)) < 0 {
			dir = dir.Scale(-1)
		}
		distance = bounds.Size().Len() * 1.14
	} else if absf(dir.Y) > .94 {
		dir = vec{Y: .45, Z: .89}
	}
	eye := center.Add(dir.Scale(distance))
	eye.Y = min(ceilingY-.18, max(.22, eye.Y))
	w.objectView = &objectView{center: center, eye: eye}
	w.pending, w.travel, w.walking = -1, false, false
	w.target = w.player
	w.planner().route = nil
	return true
}

func (w *world) objectHint(d *core.Drawing, width float32) {
	if !w.sitting() && w.objectView == nil {
		return
	}
	text := "F  ·  返回"
	if w.sitting() {
		text = "F  ·  起身"
	}
	font := core.Font{Size: 14, Weight: core.FontWeightSemibold}
	tw := float32(d.TextMetrics(text, font).Width)
	d.SetFillColor(core.RGBA(0x10213a, .91)).BeginPath().RoundRect((width-tw)/2-14, 62, tw+28, 32, 16).Fill()
	d.SetFillColor(core.RGB(0xffdc89)).FillText(text, (width-tw)/2, 83, font)
}
