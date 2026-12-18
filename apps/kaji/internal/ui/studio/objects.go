package studio

import (
	"math"
	"strings"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
)

type reserveChair struct {
	room string
	slot int
	node *scene3d.Node
}

func (f Floor) occupied(room string, slot int) bool {
	if f.Room == room {
		return f.Names[slot] != ""
	}
	c, _ := f.crewFor(room)
	return c.Names[slot] != ""
}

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
	return f.occupied(seat.room, seat.slot)
}

func (w *world) useChair(room string, hit vec, f Floor) bool {
	r, ok := w.storey().room(room)
	if !ok || r.upper && r.ID == "lobby" {
		return false
	}
	best := float32(.85)
	slot := -1
	hit.Y = 0
	for i, s := range r.Seats {
		if i >= r.Stations && !f.occupied(room, i) {
			continue
		}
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
	r, ok := w.storey().room(a.room)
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
	r, _ := w.storey().room(w.seatUse.room)
	return r.at(r.Seats[w.seatUse.slot].Pos)
}

// A click tests visible triangles only. Keep the original ray parameter when moving into model space.
func (w *world) pickObject(ray math3d.Ray, f Floor) (string, string, *scene3d.Node, vec) {
	if w.built == nil || f.Lift != 0 || f.Closeup || f.Menu {
		return "", "", nil, vec{}
	}
	limit := float32(110)
	if f.FirstPerson {
		limit = 6
	}
	var picked *scene3d.Node
	var room, kind string
	for _, d := range w.built.Drawables {
		id, ok := officeRoom(d.Object)
		if !ok {
			continue
		}
		station := strings.HasPrefix(d.Node.Name, "detail_")
		if station {
			r, found := f.storey().room(id)
			if !found || (!r.upper && !island(*r) && id != "lobby" && id != "meeting") || d.Node.Name != "detail_"+id {
				continue
			}
		}
		near, _, hit := ray.IntersectAABB(d.Node.WorldBounds())
		if !hit || near >= limit || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
			continue
		}
		mat, ok := d.Node.WorldMatrix().Inverse()
		if !ok {
			continue
		}
		local := math3d.Ray{Origin: mat.TransformPoint(ray.Origin), Dir: mat.TransformDir(ray.Dir)}
		for _, p := range d.Parts {
			tex := p.Material.BaseColorTexture
			live := tex != nil && (tex.Name == "studio-wall0" || id == "lobby" && tex.Name == "studio-build")
			review := station && p.Material.BaseColorTexture != nil && p.Material.BaseColorTexture.Name == "studio-review"
			if station && !review && !live && (f.Upper || id == "meeting" && tex == nil) {
				r, _ := f.storey().room(id)
				if !island(*r) {
					continue
				}
			}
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
				if live {
					kind = "live"
					continue
				}
				if station {
					if ray.At(t).Y < .05 {
						continue
					}
					kind = "monitor"
					if review {
						continue
					}
					switch id {
					case "engineering":
						kind = "board"
						if p.Material.BaseColorTexture != nil && p.Material.BaseColorTexture.Name == "studio-play" {
							kind = "playtest"
						}
					case "lobby":
						kind = "board"
						if id == "lobby" && f.Upper && local.At(t).Z > -.1 {
							kind = "figure"
						}
					case "lounge":
						kind = "playtest"
						if f.Level == 3 {
							kind = "board"
						}
					case "design":
						kind = "exhibit"
					}
					continue
				}
				switch {
				case d.Object == "prop_lobby_ken" || d.Object == "prop_lobby_luna":
					kind = "figure"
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
	at := ray.At(limit)
	if picked != nil && kind == "" {
		if r, ok := w.storey().room(room); ok && at.Y > .68 && at.Y < 1.15 {
			pt := r.local(at)
			if r.Kind == "desk" && absf(pt.X) < 1.56 && absf(pt.Z) < 1.35 || !r.upper && r.Kind == "lobby" && absf(pt.X) < 2.2 && absf(pt.Z) < .91 {
				kind = "monitor"
			}
		}
		if room == "floor" && at.Y > .68 && at.Y < 1.25 && absf(at.X+2.8) < 1.45 && absf(at.Z+1.1) < .68 {
			kind = "monitor"
		}
	}
	return kind, room, picked, at
}

func floorDesk(level int) int {
	switch level {
	case 1:
		return ProjectBoard
	case 2:
		return Operations
	case 3:
		return Library
	case 4:
		return LiveBoard
	}
	return CEOOffice
}

func (w *world) useObject(ray math3d.Ray, f Floor) bool {
	kind, room, picked, at := w.pickObject(ray, f)
	if picked == nil || kind == "" {
		return false
	}
	switch {
	case w.inspect != nil && (kind == "round_table" || room == "meeting" && kind == "monitor" && at.Y < 1.15):
		w.inspect(MeetingTable)
		return true
	case w.inspect != nil && kind == "shelf_books":
		w.inspect(Library)
		return true
	case w.inspect != nil && (kind == "rack" || room == "data" && kind == "monitor" && func() bool { r, ok := f.storey().room(room); return ok && absf(r.local(at).X) > 2.7 }()):
		w.inspect(Operations)
		return true
	case kind == "live" && w.inspect != nil:
		w.inspect(LiveBoard)
		return true
	case kind == "playtest" && w.inspect != nil:
		w.inspect(Playtest)
		return true
	case kind == "exhibit" || kind == "figure":
		r, _ := w.storey().room(room)
		x := max(float32(-.88), min(float32(.88), float32(math.Round(float64(r.local(at).X/.88)))*.88))
		center := r.world(vec{X: x, Y: 1.385, Z: -.21})
		eye := center.Add(vec{Z: 1.89})
		if kind == "figure" {
			side := float32(1)
			if r.local(at).X < 0 {
				side = -1
			}
			center = r.world(vec{X: side * 2.58, Y: 1.24, Z: .52})
			eye = center.Add(vec{X: -side * .96, Y: .18, Z: 1.95})
		}
		w.objectView = &objectView{center: center, eye: eye}
		w.pending, w.walking, w.travel = -1, false, false
		w.planner().route = nil
		w.target = w.player
		return true
	case kind == "chair" || kind == "sofa" || kind == "sofa_long":
		if w.useChair(room, at, f) {
			return true
		}
	case strings.HasPrefix(kind, "monitor") || kind == "screen" || kind == "strip" || kind == "rack":
		if room == "floor" && w.inspect != nil {
			w.inspect(floorDesk(f.Level))
			return true
		}
		if room != "floor" {
			if room == w.room && w.inspect != nil {
				if r, ok := f.storey().room(room); ok && r.Kind == "desk" && !island(*r) {
					c, _ := f.crewFor(room)
					closest, distance := -1, float32(1.8)
					for i, s := range r.Seats {
						if i >= len(c.Names) || c.Names[i] == "" {
							continue
						}
						p := r.at(s.Pos)
						dist := float32(math.Hypot(float64(p.X-at.X), float64(p.Z-at.Z)))
						if dist < distance {
							closest, distance = i, dist
						}
					}
					if closest >= 0 {
						w.inspect(closest)
						return true
					}
				}
				w.inspect(Department)
			} else {
				w.walkInto(room)
			}
			return true
		}
	case kind == "board":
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

// Only query while aiming. A press always performs a fresh hit test.
func (w *world) aimHint(d *core.Drawing, cam *scene3d.Camera, width, height float32, f Floor) {
	if !f.Office || !f.FirstPerson || f.Menu || f.Lift != 0 || w.sitting() || w.built == nil {
		return
	}
	x, y := width/2, height/2
	if w.elapsed >= w.nextAim {
		w.nextAim = w.elapsed + .12
		kind, room, _, _ := w.pickObject(cam.ScreenRay(x, y, width, height), f)
		switch {
		case kind == "live" || kind == "playtest":
			w.aimAction = "实时大屏"
		case kind == "figure":
			w.aimAction = "查看雕塑"
		case kind == "exhibit":
			w.aimAction = "查看立绘"
		case kind == "":
			w.aimAction = ""
		case kind == "board" || kind == "round_table" || kind == "shelf_books":
			w.aimAction = "项目看板"
		case kind == "chair" || kind == "sofa" || kind == "sofa_long":
			w.aimAction = "座位"
		case strings.HasPrefix(kind, "monitor") || kind == "screen" || kind == "strip" || kind == "rack":
			w.aimAction = "查看部门"
			if room == "floor" {
				w.aimAction = "公司总览"
			}
		default:
			w.aimAction = "近看"
		}
	}
	d.SetFillColor(core.RGBA(0x122236, .6)).BeginPath().RoundRect(x-3, y-3, 6, 6, 3).Fill()
	d.SetFillColor(core.RGB(0xffedc0)).BeginPath().RoundRect(x-2, y-2, 4, 4, 2).Fill()
	if w.aimAction == "" {
		return
	}
	text := "F  ·  " + w.aimAction
	font := core.Font{Size: 13, Weight: core.FontWeightSemibold}
	tw := float32(d.TextMetrics(text, font).Width)
	d.SetFillColor(core.RGBA(0x10213a, .88)).BeginPath().RoundRect(x-tw/2-11, y+18, tw+22, 28, 14).Fill()
	d.SetFillColor(core.RGB(0xffe2a1)).FillText(text, x-tw/2, y+36, font)
}
