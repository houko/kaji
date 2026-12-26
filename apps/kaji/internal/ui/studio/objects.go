package studio

import (
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type reserveChair struct {
	room string
	slot int
	node *scene3d.Node
}

func (f Floor) occupied(room string, slot int) bool {
	if f.Room == room {
		c := Crew{Room: room, Names: f.Names}
		f.vacateHidden(&c)
		return c.Names[slot] != ""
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

func (w *world) ensurePickables() *officeScene {
	s := w.officeNodes()
	if s.pickablesReady {
		return s
	}
	s.pickablesReady = true
	byRoom := make(map[string][]pickableEntry, 16)
	var roomOrder []string
	var dynEntries []pickableEntry
	total := 0
	for _, d := range w.built.Drawables {
		id, ok := officeRoom(d.Object)
		// Upholstery buttons and trim sit on the interactive mesh. Let the ray reach the underlying chair, panel or equipment.
		if !ok || d.Node.Name == "fittings" {
			continue
		}
		station := strings.HasPrefix(d.Node.Name, "detail_")
		if station && d.Node.Name != "detail_"+id {
			continue
		}
		dyn := d.Node == s.booth[0] || d.Node == s.booth[1]
		if !dyn {
			for p := d.Node; p != nil; p = p.Parent() {
				if p == s.terraceLeaves[0] || p == s.terraceLeaves[1] ||
					p == s.liftLeaves[0][0] || p == s.liftLeaves[0][1] ||
					p == s.liftLeaves[1][0] || p == s.liftLeaves[1][1] {
					dyn = true
					break
				}
			}
		}
		entry := pickableEntry{
			drawable: d,
			room:     id,
			station:  station,
			dynamic:  dyn,
			bounds:   d.Node.WorldBounds(),
		}
		total++
		if dyn {
			dynEntries = append(dynEntries, entry)
			continue
		}
		if _, seen := byRoom[id]; !seen {
			roomOrder = append(roomOrder, id)
		}
		byRoom[id] = append(byRoom[id], entry)
	}
	entries := make([]pickableEntry, 0, total)
	groups := make([]pickableGroup, 0, len(roomOrder))
	for _, rm := range roomOrder {
		items := byRoom[rm]
		start := len(entries)
		box := items[0].bounds
		for i := range items {
			entries = append(entries, items[i])
			box = box.Union(items[i].bounds)
		}
		groups = append(groups, pickableGroup{room: rm, box: box, start: start, end: len(entries)})
	}
	dynIdx := make([]int, 0, len(dynEntries))
	for i := range dynEntries {
		dynIdx = append(dynIdx, len(entries))
		entries = append(entries, dynEntries[i])
	}
	s.pickables = entries
	s.pickableGroups = groups
	s.pickableDynamic = dynIdx
	return s
}

func (e *pickableEntry) ensureParts() []pickablePart {
	if e.partsReady {
		return e.parts
	}
	e.partsReady = true
	d := e.drawable
	parts := make([]pickablePart, len(d.Parts))
	for i, p := range d.Parts {
		texName := ""
		hasTex := p.Material.BaseColorTexture != nil
		if hasTex {
			texName = p.Material.BaseColorTexture.Name
		}
		parts[i] = pickablePart{
			mesh:       p.Mesh,
			meshBounds: p.Mesh.Bounds(),
			texName:    texName,
			hasTex:     hasTex,
		}
	}
	e.parts = parts
	return parts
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
	floorPlan := f.storey()
	var picked *scene3d.Node
	var room, kind string
	s := w.ensurePickables()
	entries := s.pickables
	testEntry := func(e *pickableEntry, checkAABB bool) {
		d := e.drawable
		id := e.room
		station := e.station
		var r *roomLayout
		if station {
			var found bool
			r, found = floorPlan.room(id)
			if !found || (!r.upper && !island(*r) && id != "lobby" && id != "meeting") {
				return
			}
		}
		if checkAABB {
			bounds := e.bounds
			if e.dynamic {
				bounds = d.Node.WorldBounds()
			}
			near, _, hit := ray.IntersectAABB(bounds)
			if !hit || near >= limit {
				return
			}
		}
		if !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
			return
		}
		var mat math3d.Mat4
		var ok bool
		if e.dynamic {
			mat, ok = d.Node.WorldMatrix().Inverse()
		} else {
			if !e.invReady {
				e.invWorld, e.invOK = d.Node.WorldMatrix().Inverse()
				e.invReady = true
			}
			mat, ok = e.invWorld, e.invOK
		}
		if !ok {
			return
		}
		local := math3d.Ray{Origin: mat.TransformPoint(ray.Origin), Dir: mat.TransformDir(ray.Dir)}
		parts := e.ensureParts()
		for pi := range parts {
			pp := &parts[pi]
			live := pp.hasTex && (pp.texName == "studio-wall0" || id == "lobby" && pp.texName == "studio-build")
			review := station && pp.hasTex && pp.texName == "studio-review"
			if station && !review && !live && (f.Upper || id == "meeting" && !pp.hasTex) {
				if !island(*r) {
					continue
				}
			}
			if near, _, ok := local.IntersectAABB(pp.meshBounds); !ok || near >= limit {
				continue
			}
			mesh := &pp.mesh
			positions := mesh.Positions
			indices := mesh.Indices
			for j := 0; j+2 < len(indices); j += 3 {
				t, _, _, hit := local.IntersectTriangle(positions[indices[j]], positions[indices[j+1]], positions[indices[j+2]])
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
					kind = stationUse(f.Kind, id, f.Level, pp.hasTex && pp.texName == "studio-play")
					if id == "lobby" && f.Upper && local.At(t).Z > -.1 {
						kind = exhibitPick(f.Kind)
					}
					continue
				}
				switch {
				case atriumExhibit(d.Object) != "":
					kind = atriumExhibit(d.Object)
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
	// Test hit room groups front-to-back so closer hits tighten limit and skip occluded rooms.
	type groupHit struct {
		idx  int
		near float32
	}
	var hitBuf [16]groupHit
	hits := hitBuf[:0]
	for gi := range s.pickableGroups {
		g := &s.pickableGroups[gi]
		near, _, hit := ray.IntersectAABB(g.box)
		if !hit || near >= limit {
			continue
		}
		hits = append(hits, groupHit{idx: gi, near: near})
	}
	for i := 1; i < len(hits); i++ {
		cur := hits[i]
		j := i - 1
		for j >= 0 && hits[j].near > cur.near {
			hits[j+1] = hits[j]
			j--
		}
		hits[j+1] = cur
	}
	var entryBuf [48]groupHit
	for _, gh := range hits {
		if gh.near >= limit {
			break
		}
		g := &s.pickableGroups[gh.idx]
		entryHits := entryBuf[:0]
		for idx := g.start; idx < g.end; idx++ {
			near, _, hit := ray.IntersectAABB(entries[idx].bounds)
			if !hit || near >= limit {
				continue
			}
			entryHits = append(entryHits, groupHit{idx: idx, near: near})
		}
		// Test hit entries within the room front-to-back so closer meshes tighten limit and skip occluded meshes.
		for i := 1; i < len(entryHits); i++ {
			cur := entryHits[i]
			j := i - 1
			for j >= 0 && entryHits[j].near > cur.near {
				entryHits[j+1] = entryHits[j]
				j--
			}
			entryHits[j+1] = cur
		}
		for _, eh := range entryHits {
			if eh.near >= limit {
				break
			}
			testEntry(&entries[eh.idx], false)
		}
	}
	for _, idx := range s.pickableDynamic {
		testEntry(&entries[idx], true)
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

// gameKind reports whether a company type plays as a game studio. An empty or unknown type does, as it does for the room names.
func gameKind(kind string) bool {
	_, known := protocol.StudioKindSpecs[kind]
	return kind == protocol.StudioKindGame || !known
}

// stationUse is what clicking a room's station opens for a company type. The props are shared, so a game studio playtests on the lounge consoles and the engineering play screen and looks at character art on the design wall, while every other type has no playtest: those screens open the live board, where its demo, client presentation or preview shows as work in progress, and the design wall gets a plain closer look instead of the character art hint. playScreen marks the engineering screen that shows the build in play.
func stationUse(kind, room string, level int, playScreen bool) string {
	game := gameKind(kind)
	demo := "live"
	if game {
		demo = "playtest"
	}
	switch room {
	case "engineering":
		if playScreen {
			return demo
		}
		return "board"
	case "lobby":
		return "board"
	case "lounge":
		// The 4F lounge is the screening room, whose wall is a presentation board rather than a play corner.
		if level == 3 {
			return "board"
		}
		return demo
	case "design":
		if game {
			return "exhibit"
		}
		return "showcase"
	}
	return "monitor"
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
	case kind == "exhibit" || kind == "showcase" || kind == "figure" || kind == "plinth":
		r, _ := w.storey().room(room)
		x := max(float32(-.88), min(float32(.88), float32(math.Round(float64(r.local(at).X/.88)))*.88))
		center := r.world(vec{X: x, Y: 1.385, Z: -.21})
		eye := center.Add(vec{Z: 1.89})
		if kind == "figure" || kind == "plinth" {
			side := float32(1)
			if r.local(at).X < 0 {
				side = -1
			}
			// A statue is framed on its chest; a company's prop on the pedestal stands lower.
			height := float32(1.24)
			if kind == "plinth" {
				height = 1.05
			}
			center = r.world(vec{X: side * 2.58, Y: height, Z: .52})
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

func (w *world) objectHint(d *core.Drawing, width float32, hints AimHints) {
	if !w.sitting() && w.objectView == nil {
		return
	}
	text := "F  ·  " + hints.Back
	if w.sitting() {
		text = "F  ·  " + hints.StandUp
	}
	font := core.Font{Size: 14, Weight: core.FontWeightSemibold}
	tw := float32(d.TextMetrics(text, font).Width)
	d.SetFillColor(core.RGBA(0x10213a, .91)).BeginPath().RoundRect((width-tw)/2-14, 62, tw+28, 32, 16).Fill()
	d.SetFillColor(core.RGB(0xffdc89)).FillText(text, (width-tw)/2, 83, font)
}

// AimHints are the localized action labels of the crosshair and the object view. The screen fills them because the scene has no locale.
type AimHints struct {
	Back, StandUp, LiveBoard, Sculpture, Artwork, Board, Seat, Department, Company, Closer string
}

// action names what pressing F does on an object of this kind, or "" when nothing is aimed at.
func (h AimHints) action(kind, room string) string {
	switch {
	case kind == "":
		return ""
	case kind == "live" || kind == "playtest":
		return h.LiveBoard
	case kind == "figure":
		return h.Sculpture
	case kind == "exhibit":
		return h.Artwork
	case kind == "board" || kind == "round_table" || kind == "shelf_books":
		return h.Board
	case kind == "chair" || kind == "sofa" || kind == "sofa_long":
		return h.Seat
	case strings.HasPrefix(kind, "monitor") || kind == "screen" || kind == "strip" || kind == "rack":
		if room == "floor" {
			return h.Company
		}
		return h.Department
	}
	return h.Closer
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
		w.aimAction = f.Hints.action(kind, room)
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
