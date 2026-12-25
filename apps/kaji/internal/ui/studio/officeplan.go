package studio

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
)

// officePlan holds the office floor's movement state: zoom, routes and collisions.
type officePlan struct {
	priorZoom, priorPitch float32
	// zoom is the user's preferred distance in metres. dist follows the active target.
	zoom  float32
	menu  bool
	dist  float32
	focus vec
	ready bool
	// route is what remains of the walk to w.target, nearest waypoint first.
	route []vec
	floor Floor
	// pitch is how steeply the camera looks down, which a vertical drag changes.
	pitch float32
	// Keep the player’s chosen angle while the lift picker frames the doors.
	savedOrbit, savedPitch   float32
	overheadOrbit, lookPitch float32
	walkSpeed                float32
	// pan is the drag translation already applied to the view.
	pan core.Point
	// twist is the trackpad rotation already applied to the view.
	twist float32
	// Last cumulative trackpad scale, or zero outside an active pinch.
	pinchScale float32
	// Saved camera orientation before entering Central Control Room mode.
	controlSaved      bool
	savedControlZoom  float32
	savedControlPitch float32
	savedControlOrbit float32
}

const (
	zoomNear     = 9
	zoomDefault  = 18
	zoomFar      = 64
	officePitch  = .96
	officeFOV    = .62
	officeSpin   = 1.6 // radians per second Q and E turn the view
	playerRadius = .28
	// Control Room tactical overview and focus camera presets.
	controlOverviewZoom  = 46
	controlOverviewPitch = 1.04
	controlFocusRoomZoom = 22
	controlFocusSeatZoom = 16.5
	controlFocusPitch    = .94
	// overviewSide is how much further the overview steps back when the view looks along the floor's long axis (east or west) instead of across it, so the whole floor stays in frame.
	overviewSide = 30
	seatedHead   = 1.18
	standHead    = 1.61
	ceilingY     = 3.60
	wheelNotch   = 40 // points a wheel notch scrolls on macOS
	travelPace   = 8
	// Negative pitch looks up. Below the overhead range, ease into a lower follow camera.
	dragTurn    = 640
	dragTilt    = .005
	pitchMin    = -.42
	overheadMin = .6
	lowPitch    = .12
	pitchMax    = 1.3
)

func (w *world) planner() *officePlan {
	if w.plan == nil {
		w.plan = &officePlan{zoom: zoomDefault, dist: zoomDefault, pitch: officePitch}
	}
	return w.plan
}

func (w *world) canZoom() bool {
	p := w.planner()
	if p.floor.ControlRoom {
		return w.office && p.floor.Lift == 0
	}
	return w.office && !p.menu && !p.floor.FirstPerson && p.floor.Lift == 0
}

func (p *officePlan) scaleDistance(factor float32) {
	p.zoom = max(zoomNear, min(zoomFar, p.zoom*factor))
}

// Scale distance proportionally so small gestures stay precise at close range.
func (w *world) zoom(delta float32) {
	if w.canZoom() {
		w.planner().scaleDistance(float32(math.Exp(float64(delta))))
	}
}

func (w *world) scroll(dy float32) {
	w.zoom(-dy * .10 / wheelNotch)
}

func (w *world) pinch(e core.GestureEvent) {
	p := w.planner()
	if !w.canZoom() || e.Phase == core.GestureCancelled {
		p.pinchScale = 0
		return
	}
	if e.Phase == core.GestureBegan {
		p.pinchScale = 1
	}
	// NSGo includes the first and final magnification deltas in the cumulative scale.
	if p.pinchScale > 0 && e.Value > 0 {
		p.scaleDistance(p.pinchScale / e.Value)
		p.pinchScale = e.Value
	}
	if e.Phase == core.GestureEnded {
		p.pinchScale = 0
	}
}

// Gradually centre the floor as the camera pulls away from the player.
func overviewMix(distance float32) float32 {
	const start = 25
	return smooth(max(0, min(1, (distance-start)/(zoomFar-start))))
}

func (p *officePlan) aim(w *world) vec {
	if p.floor.Lift != 0 {
		return vec{X: layout.Lifts[p.floor.Lift-1], Y: 1.12, Z: layout.Bounds.Max[1]}
	}
	if p.floor.ControlRoom {
		if p.floor.FocusRoom != "" {
			if r, ok := w.storey().room(p.floor.FocusRoom); ok {
				if p.floor.FocusSeat >= 0 && p.floor.FocusSeat < len(r.Seats) {
					if sp, has := w.crewSpot(r.ID, p.floor.FocusSeat); has {
						return sp.Pos.Add(vec{Y: .9})
					}
					return r.at(r.Seats[p.floor.FocusSeat].Pos).Add(vec{Y: .9})
				}
				return vec{X: r.Center[0], Y: .9, Z: r.Center[1]}
			}
		}
		b := w.storey().Bounds
		return vec{X: (b.Min[0] + b.Max[0]) / 2, Y: .9, Z: (b.Min[1] + b.Max[1]) / 2}
	}
	back := vec{X: sin(w.orbit), Z: cos(w.orbit)}
	focus := w.player.Add(back.Scale(-1.2)).Add(vec{Y: .9})
	offset := max(0, w.player.Z-layout.Bounds.Max[1])
	focus.Z -= offset
	focus = inFrame(focus, back, w.zoomDistance(), max(overheadMin, p.pitch))
	focus.Z += offset
	mix := overviewMix(w.targetDistance())
	return focus.Scale(1 - mix).Add(back.Scale(.9).Add(vec{Y: .9}).Scale(mix))
}

// viewNear is how far in front of the focus, as a share of the camera distance, the bottom edge of the screen meets the floor at this pitch.
func viewNear(pitch float32) float32 {
	low := min(pitch+officeFOV/2, 1.55)
	return cos(pitch) - sin(pitch)/float32(math.Tan(float64(low)))
}

// drag turns the view round by a drag's horizontal travel and, on the office floor, tilts it by the vertical travel. On campus the camera can turn all the way back toward headquarters.
func (w *world) drag(e core.PanEvent) {
	p := w.planner()
	if e.Phase == core.GestureBegan {
		p.pan = core.Point{}
	}
	dx, dy := float32(e.Translation.X-p.pan.X), float32(e.Translation.Y-p.pan.Y)
	p.pan = e.Translation
	if w.office && p.floor.FirstPerson {
		w.turn(-dx * .004)
	} else {
		w.turn(-dx * 2 * math.Pi / dragTurn)
	}
	if w.office && (!p.menu || p.floor.ControlRoom) {
		if p.floor.FirstPerson && !p.floor.ControlRoom {
			p.lookPitch = max(-1.15, min(1.25, p.lookPitch+dy*.003))
		} else if p.floor.ControlRoom {
			p.pitch = max(overheadMin, min(pitchMax, p.pitch+dy*dragTilt))
		} else {
			p.pitch = max(pitchMin, min(pitchMax, p.pitch+dy*dragTilt))
		}
	}
}

// rotate turns the view with a two-finger trackpad rotation.
func (w *world) rotate(e core.GestureEvent) {
	p := w.planner()
	if e.Phase == core.GestureBegan {
		p.twist = 0
	}
	w.turn(e.Value - p.twist)
	p.twist = e.Value
}

func (w *world) turn(by float32) {
	if !w.office {
		w.orbit = wrapAngle(w.orbit + by)
		return
	}
	if !w.planner().menu || w.planner().floor.ControlRoom {
		w.orbit = wrap(w.orbit + by)
	}
}

// inFrame keeps the bottom of the view inside the floor and leaves room for the far wall above the player when looking outwards.
func inFrame(focus, back vec, distance, pitch float32) vec {
	b := layout.Bounds
	near := distance * viewNear(pitch)
	inset := distance * .16
	fit := func(v, axis, lo, hi float32) float32 {
		if axis > 0 {
			return max(lo+axis*inset, min(hi-axis*near, v))
		}
		return max(lo-axis*near, min(hi+axis*inset, v))
	}
	focus.X = fit(focus.X, back.X, b.Min[0], b.Max[0])
	focus.Z = fit(focus.Z, back.Z, b.Min[1], b.Max[1])
	return focus
}

func (w *world) targetDistance() float32 {
	if w.plan == nil {
		return zoomDefault
	}
	if w.plan.floor.Lift != 0 {
		return 7.6
	}
	if w.plan.floor.ControlRoom {
		return w.plan.zoom
	}
	if w.plan.menu {
		return 11
	}
	return w.plan.zoom
}

func (w *world) framingDistance(distance, aspect float32) float32 {
	mix := overviewMix(distance)
	s := sin(w.orbit)
	d := distance + mix*overviewSide*s*s
	if aspect > 0 {
		d += (1-mix)*10*max(0, 1-aspect) + mix*d*max(0, 1.72/aspect-1)
	}
	return d
}

func (w *world) zoomDistance() float32 {
	return w.framingDistance(w.targetDistance(), 0)
}

// snapCamera puts the camera straight on its target, as when the player is placed in a room.
func (w *world) snapCamera() {
	p := w.planner()
	p.dist = w.targetDistance()
	p.focus = p.aim(w)
	p.ready = true
}

// officeView eases the zoom and the follow and turns the view with Q and E, all the way round. Turning only happens with the panel closed.
func (w *world) officeView(dt float32, f Floor) {
	p := w.planner()
	p.menu = f.Menu
	if f.Menu || f.FirstPerson || f.Lift != 0 {
		p.pinchScale = 0
	}
	if p.floor.FirstPerson != f.FirstPerson {
		p.walkSpeed = 0
		if f.FirstPerson {
			p.overheadOrbit = w.orbit
			w.orbit = wrap(w.yaw - math.Pi)
			p.lookPitch = .14
		} else {
			w.orbit = p.overheadOrbit
		}
		p.ready = false
		w.signs = nil
	}
	if f.Lift != 0 && p.floor.Lift == 0 {
		p.savedOrbit, p.savedPitch = w.orbit, p.pitch
		w.orbit, p.pitch = math.Pi, .23
		p.ready = false
	} else if f.Lift == 0 && p.floor.Lift != 0 {
		w.orbit, p.pitch = p.savedOrbit, p.savedPitch
		p.ready = false
	}
	// Apply a camera preset only on navigation, leaving pinch and scroll under user control.
	if p.floor.Wing == 0 && f.Wing != 0 {
		p.priorZoom, p.priorPitch = p.zoom, p.pitch
	}
	if f.Wing != 0 && (p.floor.Wing != f.Wing || p.floor.WingOverview != f.WingOverview) {
		p.zoom, p.pitch = zoomDefault, officePitch
		if f.WingOverview {
			p.zoom = zoomFar
		}
		if p.floor.Wing != f.Wing {
			p.ready = false
		}
	} else if f.Wing == 0 && p.floor.Wing != 0 && p.priorZoom > 0 {
		p.zoom, p.pitch = p.priorZoom, p.priorPitch
		p.ready = false
	}
	// Smoothly transition into and out of Central Control Room tactical framing while preserving user zoom/orbit adjustments.
	if f.ControlRoom && !p.floor.ControlRoom {
		p.savedControlZoom, p.savedControlPitch, p.savedControlOrbit = p.zoom, p.pitch, w.orbit
		p.controlSaved = true
		if f.FocusRoom != "" {
			p.pitch = controlFocusPitch
			if f.FocusSeat >= 0 {
				p.zoom = controlFocusSeatZoom
			} else {
				p.zoom = controlFocusRoomZoom
			}
		} else {
			p.zoom = controlOverviewZoom
			p.pitch = controlOverviewPitch
		}
	} else if !f.ControlRoom && p.floor.ControlRoom && p.controlSaved {
		p.zoom, p.pitch, w.orbit = p.savedControlZoom, p.savedControlPitch, p.savedControlOrbit
		p.controlSaved = false
	} else if f.ControlRoom && (p.floor.FocusRoom != f.FocusRoom || p.floor.FocusSeat != f.FocusSeat) {
		if f.FocusRoom != "" {
			p.pitch = max(overheadMin, controlFocusPitch)
			if f.FocusSeat >= 0 {
				p.zoom = controlFocusSeatZoom
			} else {
				p.zoom = controlFocusRoomZoom
			}
		} else {
			p.zoom = controlOverviewZoom
			p.pitch = controlOverviewPitch
		}
	}
	p.floor = f
	if w.keys.Pressed("zoomin") || w.keys.JustPressed("zoomin") {
		w.zoom(-dt)
	}
	if w.keys.Pressed("zoomout") || w.keys.JustPressed("zoomout") {
		w.zoom(dt)
	}
	if !p.ready {
		w.snapCamera()
	}
	ease := min(1, dt*6)
	if !f.Menu || f.ControlRoom {
		if spin := float32(w.keys.Axis("orbit")); spin != 0 {
			w.orbit = wrap(w.orbit + spin*dt*officeSpin)
		}
	}
	p.dist += (w.targetDistance() - p.dist) * ease
	p.focus = p.focus.Add(p.aim(w).Sub(p.focus).Scale(ease))
}

// officeEyeY computes the camera eye Y coordinate without allocating a full scene3d.Camera.
func (w *world) officeEyeY(aspect float32) float32 {
	if w.roofView {
		return ceilingY + .8*w.framingDistance(zoomFar, aspect)*1.16
	}
	if v := w.objectView; v != nil {
		return v.eye.Y
	}
	p := w.planner()
	if p.floor.FirstPerson && !p.floor.ControlRoom && !p.floor.Closeup && w.closeup == 0 {
		rise := smooth(w.height / jumpHeight)
		eyeY := w.player.Y + standHead + .08*rise
		if w.sitting() {
			eyeY = w.seatPosition().Y + seatedHead
		}
		if w.strideMix > 0 {
			wave := cos(w.gait)
			eyeY += -.045 * wave * wave * .5 * smooth(w.strideMix) * (1 - rise)
		}
		return eyeY
	}
	dist, focus := p.dist, p.focus
	if !p.ready {
		dist, focus = w.targetDistance(), p.aim(w)
	}
	zoom := max(zoomNear, min(zoomFar, dist))
	dist = w.framingDistance(dist, aspect)
	pitch := p.pitch
	if p.floor.ControlRoom {
		pitch = max(overheadMin, pitch)
	}
	fov := float32(officeFOV)
	if pitch < overheadMin && p.floor.Lift == 0 {
		mix := smooth(min(1, (overheadMin-pitch)/(overheadMin-lowPitch)))
		lowDist := 3.2 + 2.8*(zoom-zoomNear)/(zoomFar-zoomNear)
		dist += (lowDist - dist) * mix
		focus = focus.Add(w.player.Add(vec{Y: 1.2}).Sub(focus).Scale(mix))
		fov += (1.18 - fov) * mix * (1 - w.closeup)
	}
	if pitch > 0 && pitch < overheadMin && p.floor.Lift == 0 {
		exit := smooth(min(1, max(0, (pitch-fov*.5-.01)/.16)))
		safe := max(1, (ceilingY-.42-focus.Y)/sin(pitch))
		if dist > safe {
			focus = focus.Add(w.player.Add(vec{Y: focus.Y}).Sub(focus).Scale((1 - safe/dist) * (1 - exit)))
			dist = safe + (dist-safe)*exit
		}
	}
	sinPitch := sin(pitch)
	focus.Y = max(focus.Y, .45-sinPitch*dist)
	eyeY := focus.Y + sinPitch*dist
	if w.closeup > 0 {
		at, _, head := w.cast(w.focus, p.floor)
		mix := smooth(w.closeup)
		eyeY = eyeY*(1-mix) + (at.Y+head+.77)*mix
	}
	if eyeY < ceilingY && w.closeup == 0 && p.floor.Lift == 0 && !p.floor.Portrait && !w.sitting() {
		flat := cos(pitch) * dist
		eye := focus.Add(vec{X: sin(w.orbit) * flat, Y: sinPitch * dist, Z: cos(w.orbit) * flat})
		eye, _ = w.followSightline(eye, focus)
		return eye.Y
	}
	return eyeY
}

// officeCamera starts at a 55° overhead angle and follows the player through horizontal into an upward view.
func (w *world) officeCamera(aspect float32) *scene3d.Camera {
	if w.roofView {
		at := vec{Y: ceilingY}
		dir := vec{X: sin(w.orbit) * .6, Y: .8, Z: cos(w.orbit) * .6}
		dist := w.framingDistance(zoomFar, aspect) * 1.16
		return w.setPerspectiveCamera(at.Add(dir.Scale(dist)), .82, aspect, .1, dist+150, at)
	}
	if v := w.objectView; v != nil {
		return w.setPerspectiveCamera(v.eye, .98, aspect, .025, 200, v.center)
	}
	p := w.planner()
	if p.floor.FirstPerson && !p.floor.ControlRoom && !p.floor.Closeup && w.closeup == 0 {
		yaw, pitch := w.orbit, p.lookPitch
		if p.floor.Lift != 0 {
			yaw = wrap(w.yaw - math.Pi)
			pitch = .08
		}
		rise := smooth(w.height / jumpHeight)
		eye := w.player.Add(vec{Y: standHead + .08*rise})
		if w.sitting() {
			eye = w.seatPosition().Add(vec{Y: seatedHead})
		}
		// One weight shift per stride, two footfalls. Translate the eye and aim together to keep the horizon level.
		if w.strideMix > 0 {
			wave := cos(w.gait)
			const gaitAmplitude = .5
			offset := vec{X: .034 * sin(w.gait), Y: -.045 * wave * wave, Z: -.012 * sin(2*w.gait)}
			eye = eye.Add(frame{yaw: yaw}.turn(offset).Scale(gaitAmplitude * smooth(w.strideMix) * (1 - rise)))
		}
		forward := vec{X: -sin(yaw) * cos(pitch), Y: -sin(pitch), Z: -cos(yaw) * cos(pitch)}
		return w.setPerspectiveCamera(eye, 1.18, aspect, .04, 200, eye.Add(forward))
	}
	dist, focus := p.dist, p.focus
	if !p.ready {
		dist, focus = w.targetDistance(), p.aim(w)
	}
	zoom := max(zoomNear, min(zoomFar, dist))
	dist = w.framingDistance(dist, aspect)
	pitch := p.pitch
	if p.floor.ControlRoom {
		pitch = max(overheadMin, pitch)
	}
	fov := float32(officeFOV)
	if pitch < overheadMin && p.floor.Lift == 0 {
		// Keep the player in frame at low angles without changing the stored overview zoom.
		mix := smooth(min(1, (overheadMin-pitch)/(overheadMin-lowPitch)))
		lowDist := 3.2 + 2.8*(zoom-zoomNear)/(zoomFar-zoomNear)
		dist += (lowDist - dist) * mix
		focus = focus.Add(w.player.Add(vec{Y: 1.2}).Sub(focus).Scale(mix))
		fov += (1.18 - fov) * mix * (1 - w.closeup)
	}
	// Keep the eye below the light rails until even the top ray points down. Zoom and orbit may otherwise lift it through the slab while the horizon is still visible.
	if pitch > 0 && pitch < overheadMin && p.floor.Lift == 0 {
		exit := smooth(min(1, max(0, (pitch-fov*.5-.01)/.16)))
		safe := max(1, (ceilingY-.42-focus.Y)/sin(pitch))
		if dist > safe {
			focus = focus.Add(w.player.Add(vec{Y: focus.Y}).Sub(focus).Scale((1 - safe/dist) * (1 - exit)))
			dist = safe + (dist-safe)*exit
		}
	}
	flat := cos(pitch) * dist
	// Raise the aim together with the eye so the near plane stays clear of the floor without flattening the requested pitch.
	focus.Y = max(focus.Y, .45-sin(pitch)*dist)
	eye := focus.Add(vec{X: sin(w.orbit) * flat, Y: sin(pitch) * dist, Z: cos(w.orbit) * flat})
	if w.closeup > 0 {
		at, yaw, head := w.cast(w.focus, p.floor)
		mix := smooth(w.closeup)
		// The eye sits high enough in front of the desk to look over the monitor at the face and chin. Both eye and focus shift to the person's left so the face stays clear of the room panel on the right of the screen.
		fr := frame{yaw: yaw}
		face := fr.turn(vec{X: .34, Y: head + .77, Z: 1.76})
		eye = eye.Scale(1 - mix).Add(at.Add(face).Scale(mix))
		// The speaker rises at the desk. Frame the whole head, including hats and horns, as the camera approaches.
		aim := float32(1.41)
		fov += (.74 - fov) * mix
		focus = focus.Scale(1 - mix).Add(at.Add(fr.turn(vec{X: .365, Y: aim})).Scale(mix))
	}
	near := float32(.3)
	if eye.Y < ceilingY && w.closeup == 0 && p.floor.Lift == 0 && !p.floor.Portrait && !w.sitting() {
		eye, focus = w.followSightline(eye, focus)
		near = .065
	}
	return w.setPerspectiveCamera(eye, fov, aspect, near, 200, focus)
}

// Sweep from the player rather than the smoothed aim point, which can lag behind a corner.
func (w *world) followSightline(eye, focus vec) (vec, vec) {
	l := w.storey()
	origin := w.player.Add(vec{Y: 1.2})
	ray := math3d.Ray{Origin: origin, Dir: eye.Sub(origin)}
	stop := float32(1)
	const pad = .16
	check := func(b rect, height float32) {
		box := math3d.AABB{
			Min: vec{X: b.Min[0] - pad, Z: b.Min[1] - pad},
			Max: vec{X: b.Max[0] + pad, Y: height + pad, Z: b.Max[1] + pad},
		}
		if t, _, hit := ray.IntersectAABB(box); hit && t > 0 {
			stop = min(stop, t)
		}
	}
	for _, b := range l.obstacles {
		check(b, 1.75)
	}
	for i := range l.Rooms {
		r := &l.Rooms[i]
		for _, wall := range r.Occluders {
			check(r.worldRect(wall.rect), wall.Height)
		}
	}
	if l.Bounds.contains(origin.X, origin.Z) {
		inner := math3d.AABB{Min: vec{X: l.Bounds.Min[0] + pad, Y: -1, Z: l.Bounds.Min[1] + pad}, Max: vec{X: l.Bounds.Max[0] - pad, Y: 10, Z: l.Bounds.Max[1] - pad}}
		if _, exit, hit := ray.IntersectAABB(inner); hit {
			stop = min(stop, exit)
		}
	}
	if stop >= 1 {
		return eye, focus
	}
	eye = ray.At(stop)
	// Lift above the shoulders when the available boom is too short for a clear view.
	clearance := eye.Sub(origin)
	lift := smooth(max(0, min(1, (2.35-clearance.Len())/1.65)))
	eye.Y += (3.05 - eye.Y) * lift
	return eye, focus.Add(origin.Sub(focus).Scale(1 - stop))
}

// cast is where person i of the current room is, which way they face and how high their head is. The lead stands at the board while a desk team plans or reviews and at the door when the CEO is needed; everyone else sits.
func (w *world) cast(i int, f Floor) (vec, float32, float32) {
	r, ok := w.storey().room(w.room)
	if !ok {
		return w.spot(i), 0, standHead
	}
	s := r.Seats[i]
	// Once the office has been posed, frame the person where the pose put them, including a lead still walking to the board or the door.
	if sp, ok := w.crewSpot(r.ID, i); ok {
		if sp.Standing {
			return sp.Pos, sp.Yaw, standHead
		}
		return sp.Pos, sp.Yaw, seatedHead
	}
	// Before the first office pose, and on the software adapter where nothing is posed, place them as the overlays do.
	c, _ := f.crewFor(r.ID)
	c.Room = r.ID
	for _, p := range roomPeople(r, c, f.Names) {
		if p.seat != i {
			continue
		}
		if p.standing {
			return p.pos, p.yaw, standHead
		}
		return p.pos, p.yaw, seatedHead
	}
	return r.at(s.Pos), s.Yaw, seatedHead
}

// hits reports whether a circle of radius rad at (x, z) overlaps the rectangle.
func (b rect) hits(x, z, rad float32) bool {
	dx := max(b.Min[0]-x, 0, x-b.Max[0])
	dz := max(b.Min[1]-z, 0, z-b.Max[1])
	return dx*dx+dz*dz < rad*rad
}

// The opening is aligned with the lounge. Allow enough space on both sides for the player and the door jambs.
var terraceDoor = func() rect {
	lounge, _ := layoutRoom("lounge")
	return rect{Min: [2]float32{lounge.Center[0] + lounge.Door[0] + playerRadius + .04, layout.Bounds.Max[1]}, Max: [2]float32{lounge.Center[0] + lounge.Door[1] - playerRadius - .04, layout.Terrace.Min[1] + playerRadius + .09}}
}()

func terraceHalfWidth() float32 {
	return (terraceDoor.Max[0]-terraceDoor.Min[0])/2 + playerRadius + .04
}

func terraceCenter(z float32) vec {
	return vec{X: (terraceDoor.Min[0] + terraceDoor.Max[0]) / 2, Z: z}
}

func onTerrace(p vec) bool {
	const guard = playerRadius + .1
	t := layout.Terrace
	return p.Z >= terraceDoor.Max[1] && p.Z <= t.Max[1]-guard && p.X >= t.Min[0]+guard && p.X <= t.Max[0]-guard
}

// blocked reports whether the player cannot stand at p: outside the floor or against furniture or a wall.
func (layout *officeLayout) blocked(p vec) bool {
	if !layout.Bounds.contains(p.X, p.Z) {
		return !terraceDoor.contains(p.X, p.Z) && !onTerrace(p)
	}
	for _, b := range layout.obstacles {
		if b.hits(p.X, p.Z, playerRadius) {
			return true
		}
	}
	return false
}

// slide moves the player by d, along X and then along Z, stopping each axis at the first obstacle so the player slides along walls.
func (layout *officeLayout) slide(from, d vec) vec {
	if layout.blocked(from) {
		// Never trap a player who is already overlapping something.
		return from.Add(vec{X: d.X, Z: d.Z})
	}
	to := layout.sweep(from, vec{X: d.X})
	return layout.sweep(to, vec{Z: d.Z})
}

func (layout *officeLayout) sweep(from, d vec) vec {
	// A long step can have two valid endpoints on opposite sides of fixed glazing.
	if d.Z != 0 && (from.X < terraceDoor.Min[0] || from.X > terraceDoor.Max[0]) {
		if from.Z <= terraceDoor.Min[1] {
			d.Z = min(d.Z, terraceDoor.Min[1]-from.Z)
		} else {
			d.Z = max(d.Z, terraceDoor.Max[1]-from.Z)
		}
	}
	if d.X == 0 && d.Z == 0 || !layout.blocked(from.Add(d)) {
		return from.Add(d)
	}
	lo, hi := float32(0), float32(1)
	for range 10 {
		if mid := (lo + hi) / 2; layout.blocked(from.Add(d.Scale(mid))) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return from.Add(d.Scale(lo))
}

// legClear reports whether the player can walk the straight segment from a to b.
func (layout *officeLayout) legClear(a, b vec) bool {
	d := b.Sub(a)
	d.Y = 0
	n := int(d.Len()/.05) + 1
	for k := 0; k <= n; k++ {
		if layout.blocked(a.Add(d.Scale(float32(k) / float32(n)))) {
			return false
		}
	}
	return true
}

// roomAt is the room whose floor holds p, its doorway reaching 0.4 m out into the corridor; "" in a corridor.
func (layout *officeLayout) roomAt(p vec) string {
	for i := range layout.Rooms {
		r := &layout.Rooms[i]
		l := r.local(p)
		if l.X >= -r.Half[0] && l.X <= r.Half[0] && l.Z >= -r.Half[1] && l.Z <= r.Half[1] {
			return r.ID
		}
		if l.X >= r.Door[0] && l.X <= r.Door[1] && l.Z > r.Half[1] && l.Z <= r.Half[1]+.4 {
			return r.ID
		}
	}
	return ""
}

// within is the room whose walls enclose p, without the doorway's reach.
func (layout *officeLayout) within(p vec) (*roomLayout, bool) {
	for i := range layout.Rooms {
		r := &layout.Rooms[i]
		l := r.local(p)
		if l.X > -r.Half[0] && l.X < r.Half[0] && l.Z > -r.Half[1] && l.Z < r.Half[1] {
			return r, true
		}
	}
	return nil, false
}

// corridorPath is the shortest run of corridor graph nodes from one node to another, both included (Dijkstra).
func (layout *officeLayout) corridorPath(from, to int) []int {
	g := layout.Graph
	graph := pathfind.GraphFunc[int]{Neighbors: func(dst []pathfind.GraphEdge[int], u int) []pathfind.GraphEdge[int] {
		for _, e := range g.Edges {
			v := -1
			if e[0] == u {
				v = e[1]
			} else if e[1] == u {
				v = e[0]
			}
			if v >= 0 {
				dst = append(dst, pathfind.GraphEdge[int]{To: v, Cost: float64(g.node(u).Sub(g.node(v)).Len())})
			}
		}
		return dst
	}}
	path, _, ok := pathfind.NewGraphSearch[int]().FindDijkstra(graph, from, to)
	if !ok {
		return nil
	}
	return path
}

// Rooms are routed on a 10 cm grid that covers the room and its doorway.
const cell = .1

// roomRoute is the waypoints from one point to another inside a room, around its furniture. The first point is not included. A goal no walk reaches (a pocket behind the desks) gets no waypoints, so officeWalk heads for it with collisions and stops at the first obstacle. It searches the room's grid with 8-way A* that never cuts a blocked corner, then pulls the string through the cells in plain sight.
func (layout *officeLayout) roomRoute(r *roomLayout, from, to vec) []vec {
	if layout.legClear(from, to) {
		return []vec{to}
	}
	x0, z0 := -r.Half[0], -r.Half[1]
	cols, rows := int(2*r.Half[0]/cell), int((2*r.Half[1]+1.1)/cell)
	local := func(c pathfind.Cell) vec {
		return vec{X: x0 + (float32(c.Col)+.5)*cell, Z: z0 + (float32(c.Row)+.5)*cell}
	}
	free := make([]bool, cols*rows)
	for k := range rows {
		for c := range cols {
			free[k*cols+c] = !layout.blocked(r.world(local(pathfind.Cell{Col: c, Row: k})))
		}
	}
	grid := pathfind.GridFunc{Cols: cols, Rows: rows, Walk: func(c, k int) bool { return free[k*cols+c] }}
	nearest := func(p vec) (pathfind.Cell, bool) {
		var best pathfind.Cell
		bestD, found := float32(math.MaxFloat32), false
		for i, ok := range free {
			c := pathfind.Cell{Col: i % cols, Row: i / cols}
			if d := r.world(local(c)).Sub(p).Len(); ok && d < bestD {
				best, bestD, found = c, d, true
			}
		}
		return best, found
	}
	start, okStart := nearest(from)
	goal, okGoal := nearest(to)
	if !okStart || !okGoal {
		return nil
	}
	astar := pathfind.NewAStar()
	astar.Diagonal = true
	cells, _, ok := astar.Find(grid, start, goal)
	if !ok {
		return nil
	}
	// The real doorway can lie metres outside the grid. Shorten the A* path using the same swept body checks as walking, including both off-grid endpoints.
	points := make([]vec, 0, len(cells)+1)
	for _, c := range cells {
		points = append(points, r.world(local(c)))
	}
	if !layout.blocked(to) {
		points = append(points, to)
	}
	var out []vec
	for len(points) > 0 {
		i := len(points) - 1
		for i >= 0 && !layout.legClear(from, points[i]) {
			i--
		}
		if i < 0 {
			return nil
		}
		from = points[i]
		out = append(out, from)
		points = points[i+1:]
	}
	return out
}

// routeTo plans the walk from the player to a point in a room: out of the room the player is in, along the corridors and in through the room's door.
func (w *world) routeTo(r *roomLayout, goal vec) {
	p := w.planner()
	from, inRoom := w.storey().within(w.player)
	if inRoom && from.ID == r.ID {
		p.route = w.storey().roomRoute(r, w.player, goal)
		w.target = goal
		return
	}
	var route []vec
	at, node := w.player, -1
	if at.Z > layout.Bounds.Max[1] {
		node = w.storey().Graph.Doors["lounge"]
		at = w.storey().Graph.node(node)
		if onTerrace(w.player) {
			route = append(route, terraceCenter(terraceDoor.Max[1]+.16))
		}
		route = append(route, at)
	} else if inRoom {
		door := from.at(from.Doorway)
		route = append(route, w.storey().roomRoute(from, at, door)...)
		at, node = door, w.storey().Graph.Doors[from.ID]
	} else {
		best := float32(math.MaxFloat32)
		for i := range w.storey().Graph.Nodes {
			n := w.storey().Graph.node(i)
			if d := n.Sub(at).Len(); d < best && w.storey().legClear(at, n) {
				node, best = i, d
			}
		}
		if node < 0 {
			for i := range w.storey().Graph.Nodes {
				if d := w.storey().Graph.node(i).Sub(at).Len(); d < best {
					node, best = i, d
				}
			}
		}
	}
	for _, n := range w.storey().corridorPath(node, w.storey().Graph.Doors[r.ID]) {
		if pt := w.storey().Graph.node(n); pt.Sub(at).Len() > .01 {
			route = append(route, pt)
			at = pt
		}
	}
	route = append(route, w.storey().roomRoute(r, at, goal)...)
	p.route = route
	w.target = goal
}

// Approach the selected car through the reception corridor before showing the floor controls.
func (w *world) callLift(car int) {
	lobby, _ := w.storey().room("lobby")
	entry := lobby.at(lobby.Doorway)
	target := vec{X: layout.Lifts[car], Z: layout.Bounds.Max[1] - .4}
	if w.player.Z >= layout.Bounds.Max[1]-1.3 && w.player.Z <= layout.Bounds.Max[1] && w.storey().legClear(w.player, target) {
		w.planner().route = nil
	} else {
		w.routeTo(lobby, entry)
	}
	w.target = target
	w.planner().route = append(w.planner().route, w.target)
	w.pending = LiftA - car
	w.travel = false
}

// Direct floor clicks normally stop at walls. Only a change of side warrants routing through the lounge.
func (w *world) clickFloor(goal vec) {
	p := w.planner()
	p.route = nil
	w.target = goal
	entry := w.storey().Graph.node(w.storey().Graph.Doors["lounge"])
	landing := terraceCenter(terraceDoor.Max[1] + .16)
	if onTerrace(goal) && !onTerrace(w.player) {
		if w.player.Z <= layout.Bounds.Max[1] {
			lounge, _ := w.storey().room("lounge")
			w.routeTo(lounge, entry)
		}
		p.route = append(p.route, landing)
		w.target = goal
	} else if w.player.Z > layout.Bounds.Max[1] && layout.Bounds.contains(goal.X, goal.Z) {
		if room, ok := w.storey().within(goal); ok && !w.storey().blocked(goal) {
			w.routeTo(room, goal)
			return
		}
		if onTerrace(w.player) {
			p.route = append(p.route, landing)
		}
		p.route = append(p.route, entry)
	}
}

// officeWalk moves the player one frame along the route or toward the target, sliding along what is in the way. It reports whether the player is still walking.
func (w *world) officeWalk(dt float32) bool {
	if dt <= 0 {
		return w.walking
	}
	p := w.planner()
	goal := w.target
	if len(p.route) > 0 {
		goal = p.route[0]
	}
	delta := goal.Sub(w.player)
	delta.Y = 0
	dist := delta.Len()
	if dist <= .01 {
		if len(p.route) > 0 {
			p.route = p.route[1:]
			return len(p.route) > 0 || w.target.Sub(w.player).Len() > .01
		}
		return false
	}
	speed := float32(3.65)
	if w.keys.Pressed("sprint") {
		speed = 6.6
	}
	if w.travel {
		speed = travelPace
	} else if p.floor.FirstPerson {
		speed = 2
		if w.keys.Pressed("sprint") {
			speed = 4.5
		}
		// Ease into a stride and blend changes of pace without adding movement on release.
		speed = max(p.walkSpeed-18*dt, min(speed, p.walkSpeed+14*dt))
		p.walkSpeed = speed
	}
	stride := min(dt*speed, dist)
	step := delta.Scale(stride / dist)
	next := w.player.Add(step)
	if len(p.route) == 0 {
		next = w.storey().slide(w.player, step)
	}
	moved := next.Sub(w.player).Len()
	w.player = next
	w.yaw = float32(math.Atan2(float64(step.X), float64(step.Z)))
	w.stride(moved, speed)
	if moved < stride*.2 {
		// Pressed against a wall: stop here rather than walk on the spot.
		w.target = w.player
		p.route = nil
		return false
	}
	if len(p.route) > 0 && stride >= dist {
		p.route = p.route[1:]
	}
	return true
}
