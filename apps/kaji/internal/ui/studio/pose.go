package studio

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"math"
	"slices"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/pathfind"
	"github.com/nsgo-dev/game/pkg/scene3d"
)

func (w *world) pose(f Floor) {
	nodes := w.built.Objects
	star := nodes["star"]
	star.SetVisible(f.Star && !f.Portrait && !f.Closeup)
	star.SetPosition(starPosition(f.Room).Add(vec{Y: .9 + .13*sin(3*w.elapsed)}))
	star.SetRotation(math3d.QuatFromEuler(.16*sin(w.elapsed*2), w.orbit+.45*sin(w.elapsed), w.elapsed*.64))
	pet := nodes["spirit"]
	pet.SetVisible(f.Spirit && !f.Portrait && !f.Closeup && w.closeup < .15)
	if pet.Visible {
		// Stay above the cast's eye line even when the camera orbits past a guide.
		pet.SetPosition(w.player.Add(vec{X: -.83 * cos(w.orbit), Y: 2.22 + .08*sin(w.elapsed*3) + w.height*.4, Z: .83 * sin(w.orbit)}))
		pet.SetRotation(math3d.QuatFromEuler(0, w.orbit+.25*cos(w.elapsed), .14*sin(4*w.elapsed)))
		flap := .33 * sin(7*w.elapsed)
		pet.FindByName("wingL").SetRotation(math3d.QuatFromEuler(0, 0, -flap))
		pet.FindByName("wingR").SetRotation(math3d.QuatFromEuler(0, 0, flap))
	}
	for i := 0; i < 24; i++ {
		petal := nodes[fmt.Sprint("petal", i)]
		// Blossom only drifts over the open campus; the office floor is indoors.
		petal.SetVisible(!w.office)
		if w.office {
			continue
		}
		age := float32(math.Mod(float64(w.elapsed+float32(i)*2.39), 7))
		x := float32(i%7)*1.5 - 5 + age*.28
		petal.SetPosition(vec{X: x + .33*sin(age*2+float32(i)), Y: 4.72 - age*.66, Z: float32(i%9) - 4 + .36*cos(age)})
		petal.SetRotation(math3d.QuatFromEuler(age*2, age*3, age))
	}
	for room := range leaders {
		fr, ok := w.storey().officeFrame(room)
		if !w.office {
			nodes[room].SetVisible(room == f.Room)
			continue
		}
		nodes[room].SetVisible(ok)
		if ok {
			nodes[room].SetPosition(fr.origin)
			nodes[room].SetRotation(math3d.QuatFromEuler(0, fr.yaw, 0))
		}
	}
	nodes["hall"].SetVisible(w.office)
	nodes["bay"].SetVisible(!w.office)
	nodes["garden"].SetVisible(!w.office)
	fr := w.frame()
	actors := f.actors()
	for _, id := range castModels {
		if !w.office {
			w.officeNodes().setExpression(id, nil)
		}
		if !slices.Contains(actors[:], id) {
			nodes[id].SetVisible(false)
		}
	}
	for i, id := range actors {
		// In the office only the CEO is posed here; poseOffice seats everyone else from the floor plan.
		if w.office && i > 0 {
			break
		}
		root := nodes[id]
		if !w.office && i > 0 {
			w.crowdState().rig(root).dress(0)
		}
		shadow := nodes[fmt.Sprint("shade", i)]
		visible := i == 0 && !f.Portrait && !f.FirstPerson || i > 0 && f.Names[i-1] != ""
		if f.Portrait {
			visible = visible && i == 1
		} else if w.closeup > .76 {
			visible = visible && i == w.focus+1
		}
		root.SetVisible(visible)
		shadow.SetVisible(visible)
		if !visible {
			continue
		}
		pos, yaw := w.player, w.yaw
		t := w.elapsed + float32(i)
		swing, bob := float32(0), float32(0)
		if i > 0 {
			pos = w.spot(i - 1)
			yaw = fr.yaw + .68*wrap(float32(math.Atan2(float64(w.player.X-pos.X), float64(w.player.Z-pos.Z)))-fr.yaw)
			if f.Portrait || w.closeup > 0 {
				blend := w.closeup
				if f.Portrait {
					blend = 1
				}
				yaw += (fr.yaw - .32 - yaw) * blend
			}
			if f.Active == i-1 {
				swing = .26 * sin(7*t)
			}
		}
		if i == 0 && w.sitting() {
			pos = w.seatPosition()
			st := seated("ceo", t, w.seatUse.slot, f.Uniforms)
			st.pos, st.yaw = st.pos.Add(pos), w.yaw
			shadow.SetPosition(pos.Add(vec{Y: .02}))
			w.crowdState().rig(root).apply(st)
			continue
		}
		shadow.SetPosition(pos.Add(vec{Y: .02}))
		if i == 0 {
			st := upright(t, 0, .022, 1)
			if w.walking || w.strideMix > 0 {
				st = st.mix(walkingPose(w.gait, w.gaitSpeed), smooth(w.strideMix))
			}
			if w.jumpTime > 0 {
				st = w.jumpPose(st)
			}
			st.pos, st.yaw = st.pos.Add(pos), yaw
			w.crowdState().rig(root).apply(st)
			continue
		}
		pos.Y = bob + .008
		root.SetPosition(pos)
		root.SetRotation(math3d.QuatFromEuler(0, yaw, 0))
		// Shift weight onto one foot and relax the elbows between strides.
		rest := float32(1)
		lean := [5]float32{.05, -.07, .11, -.10, .065}[i] * rest
		bend := rest * (.19 + .045*sin(1.8*t))
		for _, joint := range []struct {
			name        string
			pitch, roll float32
		}{
			{"legL", swing + lean, -.062 + lean*.45}, {"legR", -swing - lean, .062 + lean*.45},
			{"armL", -swing*.76 + lean, -.093 + lean}, {"armR", swing*.76 - lean, .093 + lean},
			{"bootL", max(0, swing) * .84, 0}, {"bootR", max(0, -swing) * .84, 0},
			{"shoeL", 0, 0}, {"shoeR", 0, 0}, {"torso", 0, 0},
			{"cuffL", -.12 - bend + lean*2 - max(0, swing)*.68, .09}, {"cuffR", -.12 - bend - lean*2 - max(0, -swing)*.68, -.09},
			{"mantle", .055 + .041*sin(t*2.8) + float32(math.Abs(float64(swing)))*.48, .026 * sin(t)},
			{"sashL", -.075 + min(0, swing), 0}, {"sashR", -.075 + min(0, -swing), 0},
		} {
			if n := root.FindByName(joint.name); n != nil {
				if joint.name == "mantle" || joint.name == "sashL" || joint.name == "sashR" {
					n.SetScale(vec{X: 1, Y: 1, Z: 1})
				}
				n.SetRotation(math3d.QuatFromEuler(joint.pitch, 0, joint.roll))
			}
		}
		if n := root.FindByName("head"); n != nil {
			n.SetRotation(math3d.QuatFromEuler(.023*sin(2*t), .083*sin(t)+.16*w.closeup, lean*.54))
		}
	}
}

// ---- Office crew: models, instance tiers and the pose library ----

// hireModels is the order in which hires take the models their room has not used yet. Bots hash into staffModels.
var hireModels = [...]string{"scout", "pilot", "maker", "mira", "ken", "luna"}

// castModels maps each model to its outlined instance, which only the current room uses.
var castModels = map[string]string{"mira": "mira", "ken": "ken", "luna": "luna", "scout": "hire1", "pilot": "hire2", "maker": "hire3"}

func modelIndex(m string) int { return slices.Index(staffModels[:], m) }

// Persistent identities keep their model across conversations. Legacy and preview seats fall back to the original name and hire order. Only unsaved seats need a distinct fallback.
func crewModels(c Crew) [4]string {
	var out [4]string
	var used [len(staffModels)]bool
	lounge := c.Room == "lounge" || c.Phase == "rest"
	reception := c.Room == "lobby" || c.Phase == "reception"
	for i, look := range c.Looks {
		if look > 0 && c.Names[i] != "" {
			k := (look - 1) % len(staffModels)
			out[i], used[k] = staffModels[k], true
		}
	}
	for i, name := range c.Names {
		if out[i] != "" || name == "" || i > 0 && !lounge && c.Employees[i] == "" {
			continue
		}
		k := 0
		if !reception {
			h := fnv.New32a()
			identity := c.Employees[i]
			if identity == "" {
				identity = name
			}
			h.Write([]byte(identity))
			k = int(h.Sum32() % uint32(len(staffModels)))
		}
		for used[k] {
			k = (k + 1) % len(staffModels)
		}
		used[k] = true
		out[i] = staffModels[k]
	}
	for i, name := range c.Names {
		if name == "" || out[i] != "" {
			continue
		}
		for _, m := range hireModels {
			if k := modelIndex(m); !used[k] {
				used[k] = true
				out[i] = m
				break
			}
		}
	}
	return out
}

// A staffSlot assigns a pooled instance to a seat without an outlined actor.
type staffSlot struct{ crew, seat, model, n int }

// A full floor can have twelve rooms with four people each, including multiple employees with the same face.
const staffLimit = 12 * 4

// staffHalfRate is the distance from the camera past which a staff member is reposed only every other frame, half of them on each, so the CPU skins about half the distant staff per frame: the engine skips skinning a figure whose joints did not move (game scenemodel renderer_skin.go poseSkinnedMesh). From that far a pose a frame old does not show; the widest zoom puts every staff member past it. This works around the engine skinning every visible figure before culling, on one goroutine: https://github.com/nsgo-dev/nsgo-game/issues/4028
const staffHalfRate = 15

// staffBound is the radius of a sphere about a staff member's waist that holds the whole figure and its blob shadow in any pose, cape and raised arms included.
const staffBound = 1.3

// Reserve the current room's extra seats first, then prioritise decisions, active work and nearby rooms.
func (layout *officeLayout) allocateStaff(crews []Crew, current string, shown [4]bool, player vec, limit int) []staffSlot {
	type candidate struct {
		i    int
		dist float32
	}
	var order []candidate
	for i, c := range crews {
		r, ok := layout.room(c.Room)
		if !ok || c.Names == [4]string{} {
			continue
		}
		order = append(order, candidate{i, float32(math.Hypot(float64(r.Center[0]-player.X), float64(r.Center[1]-player.Z)))})
	}
	slices.SortStableFunc(order, func(a, b candidate) int {
		ca, cb := crews[a.i], crews[b.i]
		if (ca.Room == current) != (cb.Room == current) {
			if ca.Room == current {
				return -1
			}
			return 1
		}
		if ca.NeedsYou != cb.NeedsYou {
			if ca.NeedsYou {
				return -1
			}
			return 1
		}
		if ba, bb := ca.Phase == "building", cb.Phase == "building"; ba != bb {
			if ba {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.dist, b.dist)
	})
	var next [len(staffModels)]int
	var out []staffSlot
	for _, o := range order {
		for s, m := range crewModels(crews[o.i]) {
			if m == "" || (crews[o.i].Room == current && shown[s]) {
				continue
			}
			if len(out) >= limit {
				return out
			}
			k := modelIndex(m)
			out = append(out, staffSlot{crew: o.i, seat: s, model: k, n: next[k]})
			next[k]++
		}
	}
	return out
}

// The articulated joints every character model has (cast.py Piece names).
const (
	jLegL = iota
	jLegR
	jBootL
	jBootR
	jArmL
	jArmR
	jCuffL
	jCuffR
	jSashL
	jSashR
	jMantle
	jHead
	jShoeL
	jShoeR
	jTorso
	jointCount
)

var jointNames = [jointCount]string{"legL", "legR", "bootL", "bootR", "armL", "armR", "cuffL", "cuffR", "sashL", "sashR", "mantle", "head", "shoeL", "shoeR", "torso"}

// stance is a whole character pose: the root on the floor (Y lowers it into a seat), its yaw, and each joint's pitch, yaw and roll.
type stance struct {
	pos      vec
	yaw      float32
	joints   [jointCount][3]float32
	standing bool
	tuck     float32 // 0 when upright, 1 when seated
}

func smooth(k float32) float32 { return k * k * (3 - 2*k) }

func absf(v float32) float32 { return float32(math.Abs(float64(v))) }

// heading is the yaw that faces from one floor point toward another.
func heading(from, to vec) float32 {
	return float32(math.Atan2(float64(to.X-from.X), float64(to.Z-from.Z)))
}

// mix blends toward another stance.
func (s stance) mix(o stance, k float32) stance {
	out := s
	out.tuck += (o.tuck - s.tuck) * k
	out.pos = s.pos.Add(o.pos.Sub(s.pos).Scale(k))
	out.yaw = s.yaw + wrap(o.yaw-s.yaw)*k
	for j := range s.joints {
		for a := range 3 {
			out.joints[j][a] = s.joints[j][a] + (o.joints[j][a]-s.joints[j][a])*k
		}
	}
	if k >= .5 {
		out.standing = o.standing
	}
	return out
}

// slender are the models cast.py builds with long skirts (coat(): mira, luna, pilot and scout). They perch on the front of the seat so the skirt does not sink through it.
var slender = map[string]bool{"mira": true, "luna": true, "pilot": true, "scout": true}

func skinnedSeat(model string, t float32, n int) stance {
	var s stance
	leg, drop, arm, cuff := float32(-1.52), float32(-.50), float32(-.35), float32(-.7)
	if slender[model] {
		leg, drop, arm, cuff = -1.2, -.33, -.2, -.5
	}
	s.pos.Y = drop
	s.joints[jLegL] = [3]float32{leg, 0, -.05}
	s.joints[jLegR] = [3]float32{leg, 0, .05}
	s.joints[jBootL] = [3]float32{-leg, 0, 0}
	s.joints[jBootR] = [3]float32{-leg, 0, 0}
	s.joints[jArmL] = [3]float32{arm, 0, -.093}
	s.joints[jArmR] = [3]float32{arm, 0, .093}
	s.joints[jCuffL] = [3]float32{cuff, 0, .09}
	s.joints[jCuffR] = [3]float32{cuff, 0, -.09}
	s.joints[jSashL] = [3]float32{-1.2, 0, 0}
	s.joints[jSashR] = [3]float32{-1.2, 0, 0}
	s.joints[jMantle] = [3]float32{.25, 0, 0}
	s.joints[jHead] = [3]float32{.1, .25 * sin(.4*t+float32(n)), 0}
	return s
}

// typing is sit_type: forearms on the desk, arms turned slightly inward, the hands tapping in turn and the head tipped toward the screen. The forearms stay just short of level so the hands land at desk height (0.70 to 0.80 m); perching models sit higher, so their arms hang lower.
func skinnedTyping(s *stance, model string, t float32) {
	arm, cuff := float32(-.6), float32(-.88)
	if slender[model] {
		arm, cuff = -.35, -.75
	}
	key := .05 * sin(9*t)
	s.joints[jArmL] = [3]float32{arm, 0, .08}
	s.joints[jArmR] = [3]float32{arm, 0, -.08}
	s.joints[jCuffL] = [3]float32{cuff + key, 0, .09}
	s.joints[jCuffR] = [3]float32{cuff - key, 0, -.09}
	// The hands sit behind the monitors from the 55° camera, so the head carries the cue the camera sees: it glances down to the keys and back up to the screen, sweeping between the screens instead of idling with the rest of the room.
	s.joints[jHead][0] = .1 + .18 + typingNod*sin(2*math.Pi*typingGlance*t)
	s.joints[jHead][1] = .3 * sin(2*math.Pi*typingSweep*t)
}

// The shared trouser cut puts the hip joint 92 mm above the cushion and the soles on the floor.
func seated(model string, t float32, n int, uniforms bool) stance {
	if !uniforms {
		return skinnedSeat(model, t, n)
	}
	var s stance
	leg, arm, cuff := float32(-1.454), float32(-.28), float32(-.56)
	s.pos.Y = -.406
	s.tuck = 1
	s.joints[jLegL] = [3]float32{leg, 0, -.05}
	s.joints[jLegR] = [3]float32{leg, 0, .05}
	s.joints[jBootL] = [3]float32{-leg, 0, 0}
	s.joints[jBootR] = [3]float32{-leg, 0, 0}
	s.joints[jArmL] = [3]float32{arm, 0, .045}
	s.joints[jArmR] = [3]float32{arm, 0, -.045}
	s.joints[jCuffL] = [3]float32{cuff, 0, .21}
	s.joints[jCuffR] = [3]float32{cuff, 0, -.21}
	s.joints[jSashL] = [3]float32{-1.2, 0, 0}
	s.joints[jSashR] = [3]float32{-1.2, 0, 0}
	s.joints[jMantle] = [3]float32{.04, 0, 0}
	s.joints[jHead] = [3]float32{.065, .14 * sin(.4*t+float32(n+modelIndex(model))), 0}
	return s
}

// Keep the palms above the keyboard while the eyes alternate between the keys and the display.
func typing(s *stance, model string, t float32, uniforms bool) {
	if !uniforms {
		skinnedTyping(s, model, t)
		return
	}
	arm, cuff := float32(-.47), float32(-.85)
	key := .05 * sin(9*t)
	s.joints[jArmL] = [3]float32{arm, 0, .08}
	s.joints[jArmR] = [3]float32{arm, 0, -.08}
	s.joints[jCuffL] = [3]float32{cuff + key, 0, .09}
	s.joints[jCuffR] = [3]float32{cuff - key, 0, -.09}
	// The hands sit behind the monitors from the 55° camera, so the head carries the cue the camera sees: it glances down to the keys and back up to the screen, sweeping between the screens instead of idling with the rest of the room.
	s.joints[jHead][0] = .13 + typingNod*sin(2*math.Pi*typingGlance*t)
	s.joints[jHead][1] = .13 * sin(2*math.Pi*typingSweep*t+float32(modelIndex(model)))
}

const (
	typingNod    = .066 // rad the typist's head dips toward the keys and lifts to the screen
	typingGlance = .36  // glances per second between the keys and the screen
	typingSweep  = .21  // sweeps per second across the screens
)

// Animation time is separate from route speed. Accelerated trips should read as a brisk stride, even when the map compresses travel time.
func stepRate(speed float32) float32 {
	return min(speed/.72, 2.04+max(0, speed-1.5)*.195)
}

func (w *world) stride(moved, speed float32) {
	w.gait += math.Pi * stepRate(speed) * moved / speed
	w.gaitSpeed = speed
}

// A foot rolls from heel to toe during support. On the return arc it clears the floor and swings through with a bent knee.
// Offsets are the hip, knee and newly articulated shoe pivots in kaji-assets/studio/models/cast.py.
func walkingPose(phase, speed float32) stance {
	pace := math3d.Clamp((speed-1.5)/6.5, 0, 1)
	reach := float32(.317) + .039*pace
	wave := cos(phase)
	s := stance{standing: true}
	s.pos.Y = -.007 - (.052+.014*pace)*wave*wave
	for i := range 2 {
		p := phase/float32(2*math.Pi) + float32(i)*.5
		p -= float32(math.Floor(float64(p)))
		u := p * 2
		z := reach * (1 - 2*u)
		lift := float32(0)
		pitch := -.105*(1-smooth(min(1, u*4))) + .23*smooth(math3d.Clamp((u-.73)/.27, 0, 1))
		if u > 1 {
			v := u - 1
			z = reach * (2*smooth(v) - 1)
			lift = (.096 + .042*pace) * sin(math.Pi*v)
			pitch = .23 + .22*sin(math.Pi*v) - .335*smooth(v)
		}
		// Support the lower end of the sole, including the heel and toe roll.
		ankle := .096*cos(pitch) + max(.184*sin(pitch), -.072*sin(pitch)) + lift
		dy := .948 + s.pos.Y - ankle
		d := float32(math.Hypot(float64(dy), float64(z)))
		const thigh, shin = .434416, .414436
		angle := func(a, b float32) float32 {
			return float32(math.Acos(float64(math3d.Clamp((d*d+a*a-b*b)/(2*d*a), -1, 1))))
		}
		direction := float32(math.Atan2(float64(z), float64(dy)))
		upper := .04375 - direction - angle(thigh, shin)
		lower := -.04586 - direction + angle(shin, thigh)
		side := float32(1 - 2*i)
		s.joints[jLegL+i] = [3]float32{upper, 0, side * .018}
		s.joints[jBootL+i][0] = lower - upper
		s.joints[jShoeL+i][0] = pitch - lower
		// The arm opposite the leading knee swings forward. Keep elbows softly bent through the pass.
		swing := side * cos(phase-.14)
		s.joints[jArmL+i] = [3]float32{.082 + (.216+.069*pace)*swing, 0, -side * .047}
		s.joints[jCuffL+i] = [3]float32{-.259 - .17*pace + .067*swing, 0, side * .065}
		s.joints[jSashL+i][0] = -.06 + .035*swing
	}
	s.joints[jTorso] = [3]float32{.046 + .029*pace, -.078 * wave, .014 * sin(phase)}
	s.joints[jHead] = [3]float32{-.044 + .012*sin(2*phase), .066 * wave, -.012 * sin(phase)}
	s.joints[jMantle][0] = .06
	return s
}

// Keep the same rig and cloth scale as locomotion. Bend both knees before launch and absorb contact before resuming the stride.
func (w *world) jumpPose(base stance) stance {
	t := w.jumpTime
	blend := smooth(min(1, t/jumpLoad, (jumpEnd-t)/.16))
	u := max(0, min(1, (t-jumpLoad)/jumpAir))
	tuck := sin(math.Pi * u)
	load := sin(math.Pi * min(1, t/jumpLoad))
	land := sin(math.Pi * max(0, (t-jumpLoad-jumpAir)/.18))
	flex := .47*load + .43*land
	s := upright(w.elapsed, 0, 0, 1)
	s.pos.Y -= .85 * (1 - cos(flex))
	s.joints[jTorso][0] = .36*flex + .085*tuck
	s.joints[jHead][0] = -.25*flex - .05*tuck
	for i := range 2 {
		side := float32(1 - 2*i)
		knee := flex + (.40+.06*side)*tuck
		s.joints[jLegL+i][0] = -knee - .09*tuck
		s.joints[jBootL+i][0] = 2 * knee
		s.joints[jShoeL+i][0] = -knee + .28*tuck
		s.joints[jArmL+i][0] = .48*load - .31*tuck - .20*land
		s.joints[jCuffL+i][0] -= .32 * tuck
	}
	s.joints[jMantle][0] += .14*tuck + .10*land
	out := base.mix(s, blend)
	out.pos.Y += w.height
	return out
}

// Walk the return route in the opposite direction without running the animation backwards. Ease the last step into the standing pose.
func routeStride(t, distance, length, speed float32, back bool) stance {
	if back {
		distance = length - distance
	}
	phase := distance / speed * math.Pi * stepRate(speed)
	k := smooth(math3d.Clamp(min(distance, length-distance)/.32, 0, 1))
	return upright(t, 0, leadLean, 1).mix(walkingPose(phase, speed), k)
}

// upright is the campus standing pose: swing drives a stride, lean shifts the weight and rest relaxes the elbows.
func upright(t, swing, lean, rest float32) stance {
	s := stance{standing: true}
	bend := rest * (.19 + .045*sin(1.8*t))
	s.joints[jLegL] = [3]float32{swing + lean, 0, -.062 + lean*.45}
	s.joints[jLegR] = [3]float32{-swing - lean, 0, .062 + lean*.45}
	s.joints[jArmL] = [3]float32{-swing*.76 + lean, 0, -.093 + lean}
	s.joints[jArmR] = [3]float32{swing*.76 - lean, 0, .093 + lean}
	s.joints[jBootL] = [3]float32{max(0, swing) * .84, 0, 0}
	s.joints[jBootR] = [3]float32{max(0, -swing) * .84, 0, 0}
	s.joints[jCuffL] = [3]float32{-.12 - bend + lean*2 - max(0, swing)*.68, 0, .09}
	s.joints[jCuffR] = [3]float32{-.12 - bend - lean*2 - max(0, -swing)*.68, 0, -.09}
	s.joints[jMantle] = [3]float32{.055 + .041*sin(t*2.8) + absf(swing)*.48, 0, .026 * sin(t)}
	s.joints[jSashL] = [3]float32{-.075 + min(0, swing), 0, 0}
	s.joints[jSashR] = [3]float32{-.075 + min(0, -swing), 0, 0}
	s.joints[jHead] = [3]float32{.023 * sin(2*t), .083 * sin(t), lean * .54}
	s.pos.Y = .008 - .05*absf(swing)
	return s
}

// The errands: the lead stands at the board to present or at the door to call the CEO; anyone in the lounge may get up for a break at the coffee bar or the arcade.
const (
	errandNone = iota
	errandPresent
	errandCall
	errandBreak
	errandTransfer
	errandReport
)

const (
	riseTime   = .4   // seconds to stand up from the seat or sit back down
	settleTime = .3   // seconds to turn and raise the arm on arrival
	errandPace = 3.65 // the CEO's walking speed
	leadLean   = -.07 // the lead's weight shift when standing, as on the campus
	turnReach  = 3    // a standing lead turns to a CEO closer than this
)

// errand is one person's trip between their seat and a goal: the lead's to the board or the door, a lounge break's to its spot. p counts seconds along it; it runs back to zero when the person returns.
type errand struct {
	goal   int
	seat   int        // the seat the trip starts from: 0 for the lead
	spot   [3]float32 // a break's goal as room-local [x, z, yaw]
	pace   float32    // walking speed in m/s; zero walks at errandPace
	route  []vec      // world floor points from the seat to the goal
	length float32
	p      float32
	back   bool
}

// A lead presents a decision at the executive desk, flags other blockers at the door, or walks through a plan at the team board.
func leadErrand(r *roomLayout, c Crew) int {
	if c.Names[0] == "" || r.Call == nil {
		return errandNone
	}
	if c.Reporting && c.NeedsYou {
		return errandReport
	}
	if c.NeedsYou {
		return errandCall
	}
	if r.Kind == "desk" && r.Present != nil && (c.Phase == "planning" || c.Phase == "reviewing") {
		return errandPresent
	}
	return errandNone
}

func (e *errand) walkTime() float32 { return e.length / e.speed() }

func (e *errand) speed() float32 {
	if e.pace > 0 {
		return e.pace
	}
	return errandPace
}

func (e *errand) total() float32 {
	if e.goal == errandNone {
		return 0
	}
	return riseTime + e.walkTime() + settleTime
}

// The report point is beside the decision tray, on the public side of the desk.
var reportPoint = vec{X: -1.16, Z: .62}

func reportTarget(r *roomLayout) [3]float32 {
	p := r.local(reportPoint)
	return [3]float32{p.X, p.Z, math.Pi}
}

func (e *errand) target(r *roomLayout) [3]float32 {
	switch e.goal {
	case errandReport:
		return reportTarget(r)
	case errandPresent:
		return *r.Present
	case errandBreak:
		return e.spot
	}
	return *r.Call
}

func (e *errand) plan(r *roomLayout, goal int) {
	layout := building(r.level, r.upper)
	e.goal, e.route, e.length, e.p = goal, nil, 0, 0
	if goal == errandNone {
		return
	}
	if goal == errandReport {
		for _, p := range leadPath(r, r.Seats[0], r.Inside) {
			e.route = append(e.route, r.at(p))
		}
		// Enter from the west aisle so the route never clips the coffee bar or desk.
		const aisle = 2*4 + 1 // South-west atrium junction in the row-major corridor grid.
		for _, i := range layout.corridorPath(layout.Graph.Doors[r.ID], aisle) {
			e.route = append(e.route, layout.Graph.node(i))
		}
		e.route = append(e.route, vec{X: layout.Graph.node(aisle).X, Z: reportPoint.Z}, reportPoint)
		for i := 1; i < len(e.route); i++ {
			e.length += e.route[i].Sub(e.route[i-1]).Len()
		}
		return
	}
	g := e.target(r)
	for _, p := range leadPath(r, r.Seats[e.seat], [2]float32{g[0], g[1]}) {
		at := r.at(p)
		if n := len(e.route); n > 0 {
			e.length += at.Sub(e.route[n-1]).Len()
		}
		e.route = append(e.route, at)
	}
}

// advance moves the errand on by dt toward the wanted goal. A lead with another errand first walks back to the seat.
func (e *errand) advance(r *roomLayout, want int, dt float32) {
	if e.goal != want && e.p <= 0 {
		e.plan(r, want)
	}
	e.back = e.goal != want
	if e.back {
		e.p = max(0, e.p-dt)
	} else {
		e.p = min(e.total(), e.p+dt)
	}
}

// along is the point d metres along the route and the yaw of the segment it lies on.
func (e *errand) along(d float32) (vec, float32) {
	for i := 1; i < len(e.route); i++ {
		a, b := e.route[i-1], e.route[i]
		seg := b.Sub(a).Len()
		if seg < 1e-4 {
			continue
		}
		if d <= seg || i == len(e.route)-1 {
			k := math3d.Clamp(d/seg, 0, 1)
			return a.Add(b.Sub(a).Scale(k)), heading(a, b)
		}
		d -= seg
	}
	if len(e.route) > 0 {
		return e.route[len(e.route)-1], 0
	}
	return vec{}, 0
}

// stance poses the person on the errand: rising from the seat, walking the route, then settling into the board or door gesture, or a sip at a break. At the goal they turn toward a CEO within turnReach.
func (e *errand) stance(r *roomLayout, model string, t float32, player vec, uniforms bool) stance {
	s0 := r.Seats[e.seat]
	seat := r.at(s0.Pos)
	sit := seated(model, t, e.seat, uniforms)
	sit.pos, sit.yaw = sit.pos.Add(seat), s0.Yaw
	if e.goal == errandNone || e.p <= 0 || len(e.route) < 2 {
		return sit
	}
	flip := float32(0)
	if e.back {
		flip = math.Pi
	}
	walk := e.walkTime()
	if e.p < riseTime {
		_, yaw := e.along(0)
		rise := upright(t, 0, leadLean, 1)
		rise.pos, rise.yaw = rise.pos.Add(seat), yaw+flip
		return sit.mix(rise, smooth(e.p/riseTime))
	}
	if e.p < riseTime+walk {
		d := (e.p - riseTime) * e.speed()
		at, yaw := e.along(d)
		s := routeStride(t, d, e.length, e.speed(), e.back)
		s.pos, s.yaw = vec{X: at.X, Y: s.pos.Y, Z: at.Z}, yaw+flip
		return s
	}
	g := e.target(r)
	goal := r.at([2]float32{g[0], g[1]})
	final := upright(t, 0, leadLean, 1)
	final.pos, final.yaw = final.pos.Add(goal), g[2]
	if d := goal.Sub(vec{X: player.X, Z: player.Z}).Len(); d < turnReach+.4 {
		final.yaw += wrap(heading(goal, player)-final.yaw) * smooth(math3d.Clamp((turnReach+.4-d)/.8, 0, 1))
	}
	switch e.goal {
	case errandPresent:
		final.joints[jArmR] = [3]float32{-1.25 + .15*sin(1.3*t), 0, .093}
		final.joints[jCuffR] = [3]float32{-.4, 0, -.09}
	case errandBreak:
		// A cup held at the chest, raised for a sip every three seconds.
		k := float32(0)
		if sip := float32(math.Mod(float64(t+float32(e.seat)), 3)); sip < 1 {
			k = sin(math.Pi * sip)
		}
		final.joints[jArmR] = [3]float32{-.6 - .2*k, 0, .093}
		final.joints[jCuffR] = [3]float32{-1.3 - .5*k, 0, -.09}
	default:
		final.joints[jArmR] = [3]float32{-2.6, 0, .093}
		final.joints[jCuffR] = [3]float32{-.3 + .35*sin(6*t), 0, -.09}
	}
	if k := (e.p - riseTime - walk) / settleTime; k < 1 {
		_, yaw := e.along(e.length)
		arrive := upright(t, 0, leadLean, 1)
		arrive.pos, arrive.yaw = arrive.pos.Add(goal), yaw+flip
		return arrive.mix(final, smooth(max(0, k)))
	}
	return final
}

// Lounge breaks: each sitter gets up once per breakPeriod, staggered by seat, strolls to their spot, lingers about breakDwell seconds with a drink and walks back.
const (
	breakPeriod = 32  // seconds between one sitter's breaks
	breakWindow = 10  // seconds a break is wanted: rise, walk, linger; the walk back follows
	breakPace   = 1.5 // a stroll, well under the CEO's errandPace
)

// breakSpot is where seat n of the lounge goes on a break, as room-local [x, z, yaw]: the coffee bar for most, the arcade cabinet (or the prop another company type stands in its place, furnishLounge) for the second seat on the left sofa. Other rooms have none.
func breakSpot(r *roomLayout, n int) ([3]float32, bool) {
	if r.Kind != "lounge" {
		return [3]float32{}, false
	}
	switch n {
	case 0:
		return [3]float32{-.45, -1.55, math.Pi}, true
	case 1:
		return [3]float32{-1.4, 1.3, float32(math.Atan2(-.5, .65))}, true
	case 2:
		return [3]float32{.45, -1.55, math.Pi}, true
	case 3:
		return [3]float32{1, -1.55, math.Pi}, true
	}
	return [3]float32{}, false
}

// breakWanted reports whether seat n should be on its break at time t. Breaks start a quarter period apart, and the two seats of a sofa (0 and 1, 2 and 3) are half a period apart, so a sitter never leaves while their partner is away.
func breakWanted(t float32, n int) bool {
	slot := [4]float64{0, 2, 1, 3}[n&3]
	ph := math.Mod(float64(t)+slot*breakPeriod/4+3, breakPeriod)
	return ph < breakWindow
}

// crossesRect reports whether the segment from a to b passes through the rectangle shrunk by inset on every side (Liang-Barsky clipping).
func crossesRect(a, b [2]float32, o rect, inset float32) bool {
	t0, t1 := float32(0), float32(1)
	for axis := range 2 {
		d := b[axis] - a[axis]
		lo, hi := o.Min[axis]+inset, o.Max[axis]-inset
		if d == 0 {
			if a[axis] < lo || a[axis] > hi {
				return false
			}
			continue
		}
		u0, u1 := (lo-a[axis])/d, (hi-a[axis])/d
		if u0 > u1 {
			u0, u1 = u1, u0
		}
		t0, t1 = max(t0, u0), min(t1, u1)
		if t0 > t1 {
			return false
		}
	}
	return true
}

// leadPath is the lead's walk in room-local metres from a seat to a floor point, the seat first and the goal last. The lead first steps out of the seat's own furniture (backward, else sideways toward the goal), then takes the shortest way between furniture corners (Dijkstra on a visibility graph, pathfind.GraphSearch). The lead is slimmer than the CEO's collision circle, so it fits the gaps between desks; the presenting spot's marker and the goal's own marker do not block it.
func leadPath(r *roomLayout, s seat, goal [2]float32) [][2]float32 {
	var walls, own []rect
	for _, b := range r.Obstacles {
		switch {
		case b.contains(s.Pos[0], s.Pos[1]):
			own = append(own, b)
		case b.contains(goal[0], goal[1]):
		case r.Present != nil && b.contains(r.Present[0], r.Present[1]):
		default:
			walls = append(walls, b)
		}
	}
	walls = append(walls, own...)
	free := func(p [2]float32) bool {
		if absf(p[0]) > r.Half[0] || absf(p[1]) > r.Half[1] {
			return false
		}
		for _, b := range walls {
			if b.contains(p[0], p[1]) {
				return false
			}
		}
		return true
	}
	back := [2]float32{-sin(s.Yaw), -cos(s.Yaw)}
	side := [2]float32{cos(s.Yaw), -sin(s.Yaw)}
	if (goal[0]-s.Pos[0])*side[0]+(goal[1]-s.Pos[1])*side[1] < 0 {
		side = [2]float32{-side[0], -side[1]}
	}
	exit, found := s.Pos, false
	for _, d := range [][2]float32{back, side, {-side[0], -side[1]}, {-back[0], -back[1]}} {
		for k := 1; k <= 40 && !found; k++ {
			step := .05 * float32(k)
			p := [2]float32{s.Pos[0] + d[0]*step, s.Pos[1] + d[1]*step}
			if slices.ContainsFunc(own, func(b rect) bool { return b.contains(p[0], p[1]) }) {
				continue
			}
			p = [2]float32{p[0] + d[0]*.06, p[1] + d[1]*.06}
			if !free(p) {
				break
			}
			exit, found = p, true
		}
		if found {
			break
		}
	}
	nodes := [][2]float32{exit, goal}
	const out = .06
	for _, b := range walls {
		for _, c := range [4][2]float32{{b.Min[0] - out, b.Min[1] - out}, {b.Max[0] + out, b.Min[1] - out}, {b.Min[0] - out, b.Max[1] + out}, {b.Max[0] + out, b.Max[1] + out}} {
			if free(c) {
				nodes = append(nodes, c)
			}
		}
	}
	open := func(a, b [2]float32) bool {
		for _, o := range walls {
			if crossesRect(a, b, o, .01) {
				return false
			}
		}
		return true
	}
	graph := pathfind.GraphFunc[int]{Neighbors: func(dst []pathfind.GraphEdge[int], u int) []pathfind.GraphEdge[int] {
		for v := range nodes {
			if v != u && open(nodes[u], nodes[v]) {
				dst = append(dst, pathfind.GraphEdge[int]{To: v, Cost: math.Hypot(float64(nodes[v][0]-nodes[u][0]), float64(nodes[v][1]-nodes[u][1]))})
			}
		}
		return dst
	}}
	path := [][2]float32{s.Pos}
	route, _, ok := pathfind.NewGraphSearch[int]().FindDijkstra(graph, 0, 1)
	if !ok {
		return append(path, exit, goal)
	}
	for _, v := range route {
		path = append(path, nodes[v])
	}
	return path
}

// sofaChat is sofa_chat: the pair on each sofa turn to each other now and then, nod, and every six seconds take a 1.2 s sip.
func sofaChat(s *stance, r *roomLayout, n int, t float32) {
	if sip := float32(math.Mod(float64(t+float32(n)*1.7), 6)); sip < 1.2 {
		k := sin(math.Pi * sip / 1.2)
		s.joints[jArmR][0] += (-.6 - s.joints[jArmR][0]) * k
		s.joints[jCuffR][0] += (-1.6 - s.joints[jCuffR][0]) * k
	}
	me, mate := r.Seats[n], r.Seats[n^1]
	look := math3d.Clamp(wrap(heading(r.at(me.Pos), r.at(mate.Pos))-me.Yaw), -.5, .5)
	s.joints[jHead][1] = look * (.5 + .5*sin(.23*t+float32(n)*2))
	nod := max(0, sin(.31*t+float32(n)*2)-.8) / .2
	s.joints[jHead][0] += .08 * nod * sin(4*t)
}

// attend turns a seated hire toward the presenting lead by k (0 to 1). The board is behind the desks, so a head turn alone would barely move: the hire swivels the chair up to attendSwivel and turns the head the rest of the way, up to 0.5 rad.
func attend(st *stance, lead vec, k float32) {
	want := wrap(heading(st.pos, lead)-st.yaw) * k
	body := math3d.Clamp(want, -attendSwivel, attendSwivel)
	st.yaw += body
	st.joints[jHead][1] = math3d.Clamp(want-body, -.5, .5)
}

// attendSwivel is how far a seated hire swivels toward the board; further and the knees would leave the desk's leg room.
const attendSwivel = .9

// crewStance poses one occupied seat. The lead of a room with an errand follows it, as does a lounge sitter on a break; everyone else sits: typing when building and active, gesturing when active in a meeting, chatting in the lounge, and turning their head to a presenting lead.
func crewStance(r *roomLayout, c *Crew, n int, model string, e, brk *errand, lead *stance, t float32, player vec, uniforms bool) stance {
	if n == 0 && e != nil && e.goal != errandNone {
		return e.stance(r, model, t, player, uniforms)
	}
	if brk != nil && brk.goal != errandNone && brk.p > 0 {
		return brk.stance(r, model, t, player, uniforms)
	}
	st := seated(model, t, n, uniforms)
	at := r.Seats[n]
	st.pos, st.yaw = st.pos.Add(r.at(at.Pos)), at.Yaw
	switch r.Kind {
	case "desk":
		if c.Phase == "building" && (c.Working[n] || c.Active == n) {
			typing(&st, model, t, uniforms)
		}
		if lead != nil && e != nil && e.goal == errandPresent && e.p > 0 {
			attend(&st, lead.pos, smooth(math3d.Clamp(e.p/e.total(), 0, 1)))
		}
	case "meeting":
		if c.Active == n {
			st.joints[jArmR] = [3]float32{-.9, 0, .093}
			st.joints[jCuffR] = [3]float32{-.6 + .1*sin(2.2*t), 0, -.09}
		}
	case "lounge":
		sofaChat(&st, r, n, t)
	}
	if lead == nil || e == nil || e.goal != errandPresent || e.p <= 0 {
		greet(&st, player)
	}
	return st
}

// greetReach is how close the CEO comes before a seated person looks up at them.
const greetReach = 2.2

// greet turns a seated person's head toward a CEO within greetReach, fading in over the last 0.8 m and stopping at 0.6 rad either way, past which the body would have to turn.
func greet(st *stance, player vec) {
	d := (vec{X: st.pos.X, Z: st.pos.Z}).Sub(vec{X: player.X, Z: player.Z}).Len()
	if d >= greetReach {
		return
	}
	k := smooth(math3d.Clamp((greetReach-d)/.8, 0, 1))
	look := math3d.Clamp(wrap(heading(st.pos, player)-st.yaw), -.6, .6)
	st.joints[jHead][1] += (look - st.joints[jHead][1]) * k
}

// rig is a character instance's root and joints, looked up once.
type rig struct {
	root        *scene3d.Node
	joints      [jointCount]*scene3d.Node
	accessories [3]*scene3d.Node
	jackets     [3]*scene3d.Node
	locks       *scene3d.Node
	shawl, pin  *scene3d.Node
	look        int
}

// dress changes only the instance. Returning to the campus restores the original costume and hair.
func (g *rig) dress(look int) {
	if g.joints[jShoeL] == nil || g.look == look {
		return
	}
	g.look = look
	style := -1
	if look > 0 {
		style = (look-1)/len(staffModels) - 1
	}
	for _, p := range []*scene3d.Node{g.shawl, g.pin} {
		if p != nil {
			p.SetVisible(style < 0)
		}
	}
	for n, p := range g.accessories {
		if p != nil {
			p.SetVisible(n == style)
		}
		if j := g.jackets[n]; j != nil {
			j.SetVisible(n == style)
		}
	}
	if g.locks != nil {
		scale := float32(1)
		if style == 2 {
			scale = .44
		} else if look > 0 {
			scale = .76
		}
		g.locks.SetScale(vec{X: 1, Y: scale, Z: scale})
	}
	for _, j := range []int{jSashL, jSashR, jMantle} {
		if p := g.joints[j]; p != nil {
			p.SetVisible(style < 0)
		}
	}
}

// facialPose returns the blend weights authored in cast.py. Pauses between phrases let the jaw settle.
func facialPose(cr Crew, seat int, t float32) [5]float32 {
	t += float32(seat) * .73
	period := float32(3.15) + .19*float32(seat)
	d := float32(math.Mod(float64(t), float64(period))) - 2.25
	blink := 1 - smooth(math3d.Clamp((absf(d)-.026)/.082, 0, 1))
	var voice, smile, concern float32
	switch {
	case cr.Phase == "stopped":
		concern = .85 + .1*sin(t*2)
	case cr.Phase == "review":
		smile = .9 + .08*sin(t*2)
	case cr.Phase == "rest" || cr.Phase == "reception" || cr.Phase == "idle":
		smile = .62 + .11*sin(t*1.4)
	default:
		// A slight response when addressed, with a pause between smiles.
		smile = .2 + .27*smooth(math3d.Clamp(.9*sin(t*1.1)+.3, 0, 1))
	}
	if cr.Room == "meeting" && cr.Active == seat || cr.Phase == "reviewing" && seat == 0 || cr.Phase == "reception" || cr.Phase == "review" && seat == 0 {
		voice = math3d.Clamp(.37+.29*sin(14*t)+.13*sin(23*t), 0, 1) * smooth(math3d.Clamp((sin(t*3.3)+.76)*2, 0, 1))
	}
	// Brief fixations, separated by a short saccade, instead of perpetual eye movement.
	glance := smooth(math3d.Clamp(sin(t*1.35)*10, -1, 1)*.5+.5)*2 - 1
	return [5]float32{blink, voice, smile, concern, glance * (1 - blink) * .61}
}

// Blend out the desk pose as the employee looks up to answer, then return to work as the camera leaves.
func (s *stance) address(cr Crew, seat int, t, close float32) {
	// A lead signals from across the floor, then lowers the hand to speak.
	if seat == 0 && cr.NeedsYou && s.standing {
		beat := smooth(math3d.Clamp((sin(3.3*t)-.1)*1.12, 0, 1))
		s.joints[jArmR][0] += (-.15 - .13*beat - s.joints[jArmR][0]) * close
		s.joints[jCuffR][0] += (-.66 - .52*beat - s.joints[jCuffR][0]) * close
	}
	pitch, yaw, roll := float32(-.19), float32(.23), float32(0)
	switch {
	case cr.Phase == "stopped":
		pitch, roll = -.12, -.05
	case cr.Room == "meeting" && cr.Active == seat || cr.Phase == "reviewing" && seat == 0:
		pitch += .055 * sin(5*t)
		yaw += .09 * sin(2*t)
	case cr.Phase == "review":
		pitch += .08 * sin(3*t)
		roll = .05
	default:
		yaw += .026 * sin(1.6*t)
		roll = .036 * sin(t+float32(seat))
		pitch += .021 * sin(2.4*t)
	}
	for i, goal := range [3]float32{pitch, yaw, roll} {
		s.joints[jHead][i] += (goal - s.joints[jHead][i]) * close
	}
}

func (g *rig) apply(s stance) {
	g.root.SetPosition(s.pos)
	g.root.SetRotation(math3d.QuatFromEuler(0, s.yaw, 0))
	for j, n := range g.joints {
		if n != nil {
			// Fold the back yoke and side vents clear of the chair.
			if j == jMantle && g.joints[jShoeL] != nil {
				n.SetScale(vec{X: .87 - .21*s.tuck, Y: .38 - .24*s.tuck, Z: .68 - .49*s.tuck})
			}
			if (j == jSashL || j == jSashR) && g.joints[jShoeL] != nil {
				n.SetScale(vec{X: .86, Y: .58, Z: .82})
			}
			a := s.joints[j]
			n.SetRotation(math3d.QuatFromEuler(a[0], a[1], a[2]))
		}
	}
}

// crewSpot is where one office person is this frame, for the overlays and the camera.
type crewSpot struct {
	Pos      vec // root on the floor
	Yaw      float32
	Head     vec // the head joint's pivot
	Standing bool
	// Calling is true once the lead stands at the door calling the CEO, from the moment they raise their hand.
	Calling bool
	on      bool
}

// crowd is the office staff state: cached rigs, the leads' errands and this frame's poses.
type crewLocation struct {
	room string
	seat int
}
type commute struct {
	from, to crewLocation
	path     errand
}

// Join the same furniture-aware approaches used for gestures to the CEO's corridor graph.
func (layout *officeLayout) staffRoute(from, to crewLocation) errand {
	a, _ := layout.room(from.room)
	b, _ := layout.room(to.room)
	trip := errand{goal: errandTransfer}
	add := func(p vec) {
		if n := len(trip.route); n > 0 {
			d := p.Sub(trip.route[n-1]).Len()
			if d < .001 {
				return
			}
			trip.length += d
		}
		trip.route = append(trip.route, p)
	}
	for _, p := range leadPath(a, a.Seats[from.seat], a.Inside) {
		add(a.at(p))
	}
	for _, n := range layout.corridorPath(layout.Graph.Doors[a.ID], layout.Graph.Doors[b.ID]) {
		add(layout.Graph.node(n))
	}
	approach := leadPath(b, b.Seats[to.seat], b.Inside)
	slices.Reverse(approach)
	for _, p := range approach {
		add(b.at(p))
	}
	return trip
}

// A real reassignment animates once. Mounting a snapshot or changing product floors never creates a stream of fictional arrivals.
func (c *crowd) transfer(id string, at crewLocation, model string, target stance, t, dt float32, uniforms bool) stance {
	if id == "" {
		return target
	}
	from, seen := c.locations[id]
	c.locations[id] = at
	if seen && from.room != at.room {
		c.trips[id] = &commute{from, at, building(c.level, c.upper).staffRoute(from, at)}
	}
	trip := c.trips[id]
	if trip == nil {
		return target
	}
	path := &trip.path
	path.p += dt
	if trip.to != at || path.p >= path.total() {
		delete(c.trips, id)
		return target
	}
	d := math3d.Clamp((path.p-riseTime)*path.speed(), 0, path.length)
	pos, yaw := path.along(d)
	step := routeStride(t, d, path.length, path.speed(), false)
	step.pos, step.yaw = step.pos.Add(pos), yaw
	if path.p < riseTime {
		origin, _ := building(c.level, c.upper).room(trip.from.room)
		chair := origin.Seats[trip.from.seat]
		sit := seated(model, t, trip.from.seat, uniforms)
		sit.pos, sit.yaw = sit.pos.Add(origin.at(chair.Pos)), chair.Yaw
		return sit.mix(step, smooth(path.p/riseTime))
	}
	if left := path.total() - path.p; left < settleTime {
		return step.mix(target, smooth(1-left/settleTime))
	}
	return step
}

type crowd struct {
	level     int
	upper     bool
	locations map[string]crewLocation
	trips     map[string]*commute
	product   string
	rigs      map[*scene3d.Node]*rig
	errands   map[string]*errand
	breaks    map[string]*[4]errand
	spots     map[string][4]crewSpot
	poses     [][4]stance
	models    [][4]string
	last      float32
	// castShades are the outlined cast's seat shadows, shade1..shade4; shade0 is the CEO's.
	castShades [4]string
	// tick counts office frames, and posed is the seat each staff instance was last posed for, so a distant one may keep last frame's pose (staffHalfRate); an instance that was hidden or moved to another seat is never in it.
	tick  int
	posed map[*scene3d.Node]staffSlot
}

func (w *world) crowdState() *crowd {
	if w.crowd == nil {
		c := &crowd{level: w.level, upper: w.upper, posed: map[*scene3d.Node]staffSlot{}, locations: map[string]crewLocation{}, trips: map[string]*commute{}, rigs: map[*scene3d.Node]*rig{}, errands: map[string]*errand{}, breaks: map[string]*[4]errand{}, spots: map[string][4]crewSpot{}, last: w.elapsed}
		for n := range c.castShades {
			c.castShades[n] = fmt.Sprint("shade", n+1)
		}
		w.crowd = c
	}
	return w.crowd
}

func (c *crowd) rig(root *scene3d.Node) *rig {
	if g, ok := c.rigs[root]; ok {
		return g
	}
	g := &rig{root: root, look: -1, locks: root.FindByName("looseHair"), shawl: root.FindByName("dressShawl"), pin: root.FindByName("dressPin")}
	for i, name := range []string{"readingFrames", "studioHeadphones", "pinnedHair"} {
		g.accessories[i] = root.FindByName(name)
		g.jackets[i] = root.FindByName(fmt.Sprint("officeJacket", i))
	}
	for j, name := range jointNames {
		g.joints[j] = root.FindByName(name)
	}
	c.rigs[root] = g
	return g
}

// crewSpot reports where a seat's person is this frame; false for an empty seat or before the first office frame.
func (w *world) crewSpot(room string, n int) (crewSpot, bool) {
	if w.crowd == nil || n < 0 || n > 3 {
		return crewSpot{}, false
	}
	spots, ok := w.crowd.spots[room]
	if !ok || !spots[n].on {
		return crewSpot{}, false
	}
	return spots[n], true
}

// officeCrews is every office room's crew. The current room seats the people its panel lists (f.Names and f.Active): a room without work still has the lead the CEO is about to brief, and the panel's team buttons must match the people on screen. Models hash names (crewModels), so the panel's lead keeps the look they have in every other room.
func officeCrews(f Floor, scratch *[13]Crew) []Crew {
	crews := scratch[:0]
	if f.Crews != nil {
		crews = append(crews, f.Crews[:]...)
	}
	i := slices.IndexFunc(crews, func(c Crew) bool { return c.Room == f.Room })
	if i < 0 {
		crews = append(crews, Crew{Room: f.Room, Names: f.Names, Active: f.Active})
	} else {
		crews[i].Names, crews[i].Active = f.Names, f.Active
	}
	for i := range crews {
		f.vacateHidden(&crews[i])
	}
	return crews
}

// vacate empties the seats from index from on.
func (c *Crew) vacate(from int) {
	for n := from; n < len(c.Names); n++ {
		c.Working[n], c.Looks[n], c.Employees[n], c.Names[n], c.Keys[n] = false, 0, "", "", ""
	}
	if c.Active >= from {
		c.Active = -1
	}
}

// poseOffice places every office person once the frame's camera is known. Everyone on the floor is posed from the layout; the current room's people take the outlined instances (tier A) and the other rooms share the staff pool (tier B). Both tiers use the same poses, so a room swaps tiers seamlessly when the CEO walks in.
func (w *world) poseOffice(f Floor, cam *scene3d.Camera) {
	if !w.office || w.built == nil {
		return
	}
	c := w.crowdState()
	if w.elapsed-c.last > .1 {
		// The office was not posed for a while (campus, or a stall): every staff instance takes its pose afresh.
		for node := range c.posed {
			delete(c.posed, node)
		}
	}
	dt := math3d.Clamp(w.elapsed-c.last, 0, .1)
	c.last = w.elapsed
	t := w.elapsed
	nodes := w.built.Objects
	crews := officeCrews(f, &w.officeNodes().crewScratch)
	if f.Product != c.product {
		clear(c.locations)
		clear(c.trips)
		clear(c.errands)
		clear(c.breaks)
		c.product = f.Product
	}
	for id := range c.locations {
		present := false
		for _, cr := range crews {
			if slices.Contains(cr.Employees[:], id) {
				present = true
				break
			}
		}
		if !present {
			delete(c.locations, id)
			delete(c.trips, id)
		}
	}
	c.poses = slices.Grow(c.poses[:0], len(crews))[:len(crews)]
	c.models = slices.Grow(c.models[:0], len(crews))[:len(crews)]
	for room := range c.spots {
		delete(c.spots, room)
	}
	current := -1
	for i := range crews {
		cr := &crews[i]
		c.models[i] = [4]string{}
		r, ok := w.storey().room(cr.Room)
		if !ok {
			continue
		}
		if cr.Room == f.Room {
			current = i
		}
		want := leadErrand(r, *cr)
		id := cr.Employees[0]
		if before, ok := c.locations[id]; ok && (before.room != cr.Room || c.trips[id] != nil) {
			want = errandNone
		}
		e := c.errands[r.ID]
		if e == nil {
			// A lead seen for the first time is already where the work puts them.
			e = &errand{}
			e.plan(r, want)
			e.p = e.total()
			c.errands[r.ID] = e
		}
		e.advance(r, want, dt)
		c.models[i] = crewModels(*cr)
		var breaks *[4]errand
		if _, ok := breakSpot(r, 0); ok {
			breaks = c.breaks[r.ID]
			if breaks == nil {
				breaks = &[4]errand{}
				for n := range breaks {
					breaks[n].seat, breaks[n].pace = n, breakPace
					breaks[n].spot, _ = breakSpot(r, n)
				}
				c.breaks[r.ID] = breaks
			}
			for n, m := range c.models[i] {
				want := errandNone
				// The person the CEO is talking to stays put, and an empty seat goes nowhere.
				talking := cr.Room == f.Room && w.closeup > 0 && n == w.focus
				if m != "" && !talking && breakWanted(t, n) {
					want = errandBreak
				}
				breaks[n].advance(r, want, dt)
			}
		}
		var spots [4]crewSpot
		var lead *stance
		for n, m := range c.models[i] {
			if m == "" {
				continue
			}
			var brk *errand
			if breaks != nil {
				brk = &breaks[n]
			}
			st := crewStance(r, cr, n, m, e, brk, lead, t, w.player, f.Uniforms)
			st = c.transfer(cr.Employees[n], crewLocation{r.ID, n}, m, st, t, dt, f.Uniforms)
			c.poses[i][n] = st
			if n == 0 {
				lead = &c.poses[i][0]
			}
			spots[n] = crewSpot{Pos: vec{X: st.pos.X, Z: st.pos.Z}, Yaw: st.yaw, Head: st.pos.Add(vec{Y: 1.62}), Standing: st.standing, Calling: n == 0 && (e.goal == errandCall || e.goal == errandReport) && e.p >= riseTime+e.walkTime() && !e.back, on: true}
		}
		c.spots[r.ID] = spots
	}
	// Tier A: the current room on the outlined cast.
	var shown [4]bool
	for _, m := range staffModels {
		node := nodes[castModels[m]]
		if node == nil {
			continue
		}
		n := -1
		if current >= 0 {
			n = slices.Index(c.models[current][:], m)
			if !f.Portrait && w.focus >= 0 && w.focus < len(shown) && c.models[current][w.focus] == m {
				n = w.focus
			}
		}
		visible := n >= 0
		if visible && f.Portrait {
			visible = n == 0
		} else if visible && w.closeup > .76 {
			visible = n == w.focus
		}
		node.SetVisible(visible)
		if visible && n == w.focus && w.closeup > .05 {
			weights := facialPose(crews[current], n, t)
			w.officeNodes().setExpression(castModels[m], weights[:])
		} else {
			w.officeNodes().setExpression(castModels[m], nil)
		}
		if !visible {
			continue
		}
		st := c.poses[current][n]
		if f.Portrait {
			// The portrait frames the lead standing at their seat, as on the campus.
			st = upright(t, 0, leadLean, 1)
			st.pos, st.yaw = st.pos.Add(w.spot(0)), w.frame().yaw-.32
		} else if n == w.focus && w.closeup > 0 && cam != nil {
			// The chibi cast sits below the monitor. Rise for a conversation without changing the saved seat or interrupting an errand.
			if !f.Uniforms && !st.standing {
				speaker := upright(t, 0, 0, 1)
				speaker.pos.X, speaker.pos.Z, speaker.yaw = st.pos.X, st.pos.Z, st.yaw
				st = st.mix(speaker, smooth(w.closeup))
			}
			st.yaw += wrap(heading(st.pos, cam.Pos)-.32-st.yaw) * w.closeup
			st.address(crews[current], n, t, w.closeup)
		}
		c.rig(node).dress(crews[current].Looks[n])
		c.rig(node).apply(st)
		shown[n] = true
		if shade := nodes[c.castShades[n]]; shade != nil {
			shade.SetPosition(vec{X: st.pos.X, Y: .02, Z: st.pos.Z})
		}
	}
	for n, on := range shown {
		if shade := nodes[c.castShades[n]]; shade != nil {
			shade.SetVisible(on)
		}
	}
	// Tier B: everyone else on the staff pool, hidden while a dialogue or portrait isolates the speaker.
	var slots []staffSlot
	if !f.Portrait && w.closeup <= .76 {
		slots = w.storey().allocateStaff(crews, f.Room, shown, w.player, staffLimit)
	}
	// The engine skins every visible skinned model on the CPU each frame before it culls (game scenemodel renderer_skin.go poseSkinnedParts), so staff outside the view are hidden here instead of being left to the renderer's culling. Staff cast no shadow, so nothing on screen changes.
	var view math3d.Frustum
	if cam != nil {
		w.showCeiling(cam.Pos.Y)
		view = cam.Frustum()
		follow := !w.roofView && !f.FirstPerson && !f.Closeup && f.Lift == 0 && !f.Portrait
		w.officeNodes().liftSightline(cam.Pos, w.player, follow)
		w.officeNodes().wallSightline(cam.Pos, w.player, follow)
	}
	c.tick++
	var taken [len(staffModels)][staffLimit]int
	for i, s := range slots {
		taken[s.model][s.n] = i + 1
	}
	for k, pool := range w.officeNodes().staff {
		for n, actor := range pool {
			node, shade := actor.body, actor.shade
			i := taken[k][n] - 1
			node.SetVisible(i >= 0)
			if shade != nil {
				shade.SetVisible(i >= 0)
			}
			if i < 0 {
				delete(c.posed, node)
				continue
			}
			st := c.poses[slots[i].crew][slots[i].seat]
			c.rig(node).dress(crews[slots[i].crew].Looks[slots[i].seat])
			if cam != nil && !view.IntersectsSphere(math3d.Sphere{Center: st.pos.Add(vec{Y: .95}), Radius: staffBound}) {
				node.SetVisible(false)
				if shade != nil {
					shade.SetVisible(false)
				}
				delete(c.posed, node)
				continue
			}
			if last, ok := c.posed[node]; ok && last == slots[i] && cam != nil && (c.tick+k*staffPerModel+n)%2 == 1 && st.pos.Sub(cam.Pos).Len() > staffHalfRate {
				continue
			}
			c.posed[node] = slots[i]
			c.rig(node).apply(st)
			if shade != nil {
				shade.SetPosition(vec{X: st.pos.X, Y: .02, Z: st.pos.Z})
			}
		}
	}
}
