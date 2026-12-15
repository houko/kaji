// Package studio runs the Skyport campus. Only the daemon owns assignments.
package studio

import (
	"embed"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
)

//go:embed office.scene.yaml models/*.glb
var assets embed.FS

type Floor struct {
	Room                                       string
	Names                                      [4]string
	Selected, Active                           int
	Menu                                       bool
	Portrait                                   bool
	Star, Spirit, Map, Closeup, Explore, Night bool
	Jump, Approach                             int
	// Office lays the rooms out around one hall instead of swapping a single set.
	Office bool
}

type vec = math3d.Vec3
type world struct {
	built                     *scenemodel.Built
	renderer                  *scenemodel.Renderer
	player, target            vec
	yaw, orbit, gait, elapsed float32
	walking                   bool
	closeup, height, lift     float32
	jumped, approached        int
	focus                     int
	room                      string
	pending                   int
	keys                      *input.Actions
	// In the office the player travels between rooms and the camera turns freely.
	office, travel, turn bool
	arrive               func(room string)
}

// frame places a room's set: the origin of its back edge and the yaw that turns its front, local +Z, toward the player.
type frame struct {
	origin vec
	yaw    float32
}

func (fr frame) turn(v vec) vec {
	s, c := sin(fr.yaw), cos(fr.yaw)
	return vec{X: v.X*c + v.Z*s, Y: v.Y, Z: v.Z*c - v.X*s}
}
func (fr frame) at(local vec) vec { return fr.origin.Add(fr.turn(local)) }

// A campus district sits north of a fixed terrace.
var district = frame{origin: vec{Z: -5}}

// The studio rooms ring the hall like the hours on a dial, starting with reception in the south.
var officeRooms = []string{"lobby", "product", "design", "engineering", "launch", "data", "marketing", "support", "ops", "security", "meeting", "lounge"}

const (
	officeBack  = 16   // radius of the set backs
	officeReach = 11.2 // the player stays in front of the cast
	officeEnter = 6.5  // beyond this radius the player is in a room
)

func officeYaw(i int) float32 { return math.Pi + float32(i)*2*math.Pi/float32(len(officeRooms)) }

func officeFrame(room string) (frame, bool) {
	i := slices.Index(officeRooms, room)
	if i < 0 {
		return frame{}, false
	}
	o := officeYaw(i)
	return frame{origin: vec{X: -sin(o) * officeBack, Z: -cos(o) * officeBack}, yaw: o}, true
}

// officeRoom is the room whose sector holds a point in the hall.
func officeRoom(p vec) string {
	o := float32(math.Atan2(float64(-p.X), float64(-p.Z)))
	step := 2 * math.Pi / float64(len(officeRooms))
	i := int(math.Round(float64(wrap(o-math.Pi))/step)) % len(officeRooms)
	if i < 0 {
		i += len(officeRooms)
	}
	return officeRooms[i]
}

func wrap(a float32) float32 { return float32(math.Remainder(float64(a), 2*math.Pi)) }

func (w *world) frame() frame {
	if fr, ok := officeFrame(w.room); ok && w.office {
		return fr
	}
	return district
}

// spot is where cast member i stands in the current room.
func (w *world) spot(i int) vec { return w.frame().at(positions[i].Add(vec{Z: 5})) }

// doorway is where the player arrives in front of a room.
func (w *world) doorway() vec { return w.frame().at(vec{X: -.6, Z: 8}) }

var leaders = map[string]string{
	"product": "mira", "design": "luna", "engineering": "ken", "launch": "luna", "meeting": "mira", "lounge": "ken",
	"lobby": "mira", "data": "ken", "marketing": "luna", "support": "mira", "ops": "ken", "security": "luna",
	"plaza": "mira", "archive": "ken", "guild": "luna", "observatory": "ken",
	"mill": "mira", "relay": "luna", "atelier": "ken",
}
var positions = [4]vec{{X: .52, Z: -1}, {X: -2.1, Z: -1.54}, {X: 2.18, Z: -1.19}, {X: -3.62, Z: -.91}}

// These events are separate from the non-negative character slots.
const (
	PickStar    = -2
	ToggleAtlas = -3
)

func starPosition(room string) vec {
	// Each district places its beacon on a different part of the walkable plaza.
	return map[string]vec{
		"plaza": {X: 1.94, Z: 1.48}, "archive": {X: -2.55, Z: 1.24}, "guild": {X: 2.78, Z: 2.08},
		"atelier": {X: -2.26, Z: 2.34}, "observatory": {X: 1.18, Z: .64}, "mill": {X: -1.7, Z: .5}, "relay": {X: 2.16, Z: 1.96},
	}[room]
}
func (w *world) enter(room string) {
	w.room = room
	w.closeup, w.height, w.lift = 0, 0, 0
	w.player = w.doorway()
	w.target = w.player
	w.orbit = w.frame().yaw
	w.yaw = w.frame().yaw + 2.95
	w.pending = -1
	w.travel, w.turn = false, false
}

// visit walks across the hall to another room. A campus district is a separate stage, so the player arrives at once.
func (w *world) visit(room string) {
	if _, ok := officeFrame(room); !ok || !w.office {
		w.enter(room)
		return
	}
	w.room = room
	w.target = w.doorway()
	w.pending = -1
	w.travel, w.turn = true, true
}

func (w *world) arrived() {
	w.player = w.target
	w.travel, w.turn = false, false
	w.orbit = w.frame().yaw
	w.yaw = w.frame().yaw + 2.95
}

func (w *world) setup(cx *core.Scope, dev *gpu.Device) error {
	data, err := assets.ReadFile("office.scene.yaml")
	if err != nil {
		return err
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		return err
	}
	w.built, err = scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
	if err != nil {
		return err
	}
	shadeCast(w.built)
	w.renderer, err = scenemodel.NewRenderer(cx, dev, w.built, scenemodel.RendererOptions{Retained: true})
	return err
}

// Painted surfaces carry their own lighting. The remaining meshes share the sun and its moving shadow bands.
func shadeCast(scene *scenemodel.Built) {
	for _, drawable := range scene.Drawables {
		switch drawable.Object {
		case "ceo", "mira", "ken", "luna", "hire1", "hire2", "hire3", "horizon", "garden":
		default:
			continue
		}
		for i := range drawable.Parts {
			m := &drawable.Parts[i].Material
			if drawable.Object == "garden" {
				if m.BaseColorTexture != nil {
					m.AlphaMode, m.AlphaCutoff = render3d.AlphaMask, .44
					m.DoubleSided, m.Unlit = true, true
				}
				continue
			}
			if m.BaseColorTexture != nil {
				m.Unlit = true
				continue
			}
			m.BaseColor.X *= .72
			m.BaseColor.Y *= .72
			m.BaseColor.Z *= .72
			m.Shading = scenemodel.MaterialToon
			m.Toon = scenemodel.ToonShading{Bands: 3, Smoothness: .04, Rim: .065, ShadowColor: vec{X: .16, Y: .13, Z: .24}}
			m.OutlineColor = math3d.Vec4{X: .015, Y: .01, Z: .036, W: .82}
			m.OutlineWidth, m.OutlineScreen = 1.05, true
		}
	}
}

func sin(v float32) float32 { return float32(math.Sin(float64(v))) }
func cos(v float32) float32 { return float32(math.Cos(float64(v))) }
func (w *world) camera(aspect float32) *scene3d.Camera {
	distance := float32(4.1)
	if aspect < 1 {
		distance += 6 * (1 - aspect)
	}
	side := vec{X: .56}
	if w.office {
		// The camera turns all the way round the hall, so its shoulder offset turns with it.
		side = vec{X: .56 * cos(w.orbit), Z: -.56 * sin(w.orbit)}
	}
	eye := w.player.Add(side).Add(vec{X: sin(w.orbit) * distance, Y: 1.91, Z: cos(w.orbit) * distance})
	focus := w.player.Add(side).Add(vec{X: -sin(w.orbit) * 2, Y: 1.16, Z: -cos(w.orbit) * 2})
	if w.closeup > 0 {
		fr, to := w.frame(), w.spot(w.focus)
		mix := w.closeup * w.closeup * (3 - 2*w.closeup)
		eye = eye.Scale(1 - mix).Add(to.Add(fr.turn(vec{X: -.16, Y: 1.61, Z: 1.14})).Scale(mix))
		focus = focus.Scale(1 - mix).Add(to.Add(fr.turn(vec{X: .045, Y: 1.47})).Scale(mix))
	}
	cam := scene3d.NewPerspectiveCamera(eye, .92, aspect, .08, 105)
	cam.LookAt(focus, vec{Y: 1})
	return cam
}

func (w *world) approach(i int) {
	w.pending = i
	w.travel, w.turn = false, false
	w.target = w.frame().at(positions[i].Add(vec{X: -.76, Z: 5 + 1.63}))
}

func (w *world) step(dt float32, f Floor, talk func(int)) {
	w.office = f.Office
	if w.room != f.Room {
		w.visit(f.Room)
	}
	w.elapsed += dt
	w.keys.Step()
	if f.Closeup {
		w.focus = f.Selected
		w.closeup = min(1, w.closeup+dt*3.8)
	} else {
		w.closeup = max(0, w.closeup-dt*4.7)
	}
	if (f.Map || (!f.Menu && f.Explore)) && w.keys.JustPressed("map") {
		talk(ToggleAtlas)
		return
	}
	if f.Menu {
		// Opening a room's panel on the way there finishes the trip.
		if w.travel {
			w.arrived()
		}
		w.walking = false
		w.target = w.player
		w.pending = -1
		return
	}
	if w.approached != f.Approach {
		w.approached = f.Approach
		w.approach(0)
	}
	if (w.keys.JustPressed("jump") || w.jumped != f.Jump) && w.height == 0 {
		w.lift = 5.4
	}
	w.jumped = f.Jump
	w.lift -= dt * 13.8
	w.height = max(0, w.height+w.lift*dt)
	if w.height == 0 {
		w.lift = 0
	}
	if f.Star && w.player.Sub(starPosition(f.Room)).Len() < .59 && w.height < .9 {
		talk(PickStar)
	}
	if spin := float32(w.keys.Axis("orbit")); spin != 0 {
		w.turn = false
		w.orbit += spin * dt * 1.6
	}
	if !w.office {
		w.orbit = max(-.72, min(.72, w.orbit))
	} else if w.turn {
		d := wrap(w.frame().yaw - w.orbit)
		w.orbit += d * min(1, dt*5)
		if float32(math.Abs(float64(d))) < .005 {
			w.orbit, w.turn = w.frame().yaw, false
		}
	}
	x, z := float32(w.keys.Axis("x")), float32(w.keys.Axis("z"))
	if x != 0 || z != 0 {
		w.pending = -1
		w.travel, w.turn = false, false
		w.target = w.player.Add(vec{X: x*cos(w.orbit) + z*sin(w.orbit), Z: z*cos(w.orbit) - x*sin(w.orbit)})
	}
	if w.keys.JustPressed("talk") {
		nearest := float32(math.MaxFloat32)
		for i := range positions {
			if dist := w.spot(i).Sub(w.player).Len(); f.Names[i] != "" && dist < nearest {
				w.approach(i)
				nearest = dist
			}
		}
	}
	if w.office {
		if r := w.target.Len(); r > officeReach {
			w.target = w.target.Scale(officeReach / r)
		}
	} else {
		w.target.X = max(-3.35, min(3.35, w.target.X))
		w.target.Z = max(.18, min(4.45, w.target.Z))
	}
	delta := w.target.Sub(w.player)
	dist := delta.Len()
	w.walking = dist > .01
	if w.walking {
		speed := float32(3.65)
		if w.keys.Pressed("sprint") {
			speed = 6.6
		}
		if w.travel {
			speed = 8
		}
		stride := min(dt*speed, dist)
		w.player = w.player.Add(delta.Scale(stride / dist))
		w.yaw = float32(math.Atan2(float64(delta.X), float64(delta.Z)))
		w.gait += stride * 3.8
	} else if w.travel {
		w.arrived()
	} else if w.pending >= 0 {
		i := w.pending
		w.pending = -1
		w.yaw = w.frame().yaw + math.Pi - .37
		if f.Names[i] != "" {
			talk(i)
		}
	}
	// Walking into another room's sector makes it the current room.
	if w.office && !w.travel && w.player.Len() > officeEnter {
		if room := officeRoom(w.player); room != w.room {
			w.room = room
			if w.arrive != nil {
				w.arrive(room)
			}
		}
	}
}

func (f Floor) actors() [5]string {
	actors := [5]string{"ceo", leaders[f.Room], "hire1", "hire2", "hire3"}
	if f.Room == "plaza" {
		actors[2], actors[3] = "ken", "luna"
	}
	return actors
}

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
		petal.SetVisible(true)
		age := float32(math.Mod(float64(w.elapsed+float32(i)*2.39), 7))
		x := float32(i%7)*1.5 - 5 + age*.28
		petal.SetPosition(vec{X: x + .33*sin(age*2+float32(i)), Y: 4.72 - age*.66, Z: float32(i%9) - 4 + .36*cos(age)})
		petal.SetRotation(math3d.QuatFromEuler(age*2, age*3, age))
	}
	for room := range leaders {
		fr, ok := officeFrame(room)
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
	for _, id := range []string{"mira", "ken", "luna", "hire1", "hire2"} {
		if !slices.Contains(actors[:], id) {
			nodes[id].SetVisible(false)
		}
	}
	for i, id := range actors {
		root := nodes[id]
		shadow := nodes[fmt.Sprint("shade", i)]
		visible := i == 0 && !f.Portrait || i > 0 && f.Names[i-1] != ""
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
		swing, bob := float32(0), .012*sin(t*2.8)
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
		} else if w.walking {
			swing = .43 * sin(w.gait)
			bob = .037 * float32(math.Abs(float64(sin(w.gait))))
		}
		shadow.SetPosition(pos.Add(vec{Y: .02}))
		if i == 0 {
			bob += w.height
			if w.height > 0 {
				swing = .62
			}
		}
		pos.Y = bob + .033
		root.SetPosition(pos)
		root.SetRotation(math3d.QuatFromEuler(0, yaw, 0))
		// Shift weight onto one foot and relax the elbows between strides.
		rest := float32(1)
		if i == 0 && (w.walking || w.height > 0) {
			rest = 0
		}
		lean := [5]float32{.05, -.07, .11, -.10, .065}[i] * rest
		bend := rest * (.19 + .045*sin(1.8*t))
		for _, joint := range []struct {
			name        string
			pitch, roll float32
		}{
			{"legL", swing + lean, -.062 + lean*.45}, {"legR", -swing - lean, .062 + lean*.45},
			{"armL", -swing*.76 + lean, -.093 + lean}, {"armR", swing*.76 - lean, .093 + lean},
			{"bootL", max(0, swing) * .84, 0}, {"bootR", max(0, -swing) * .84, 0},
			{"cuffL", -.12 - bend + lean*2 - max(0, swing)*.68, .09}, {"cuffR", -.12 - bend - lean*2 - max(0, -swing)*.68, -.09},
			{"mantle", .055 + .041*sin(t*2.8) + float32(math.Abs(float64(swing)))*.48, .026 * sin(t)},
			{"sashL", -.075 + min(0, swing), 0}, {"sashR", -.075 + min(0, -swing), 0},
		} {
			if n := root.FindByName(joint.name); n != nil {
				n.SetRotation(math3d.QuatFromEuler(joint.pitch, 0, joint.roll))
			}
		}
		if n := root.FindByName("head"); n != nil {
			n.SetRotation(math3d.QuatFromEuler(.023*sin(2*t), .083*sin(t)+.16*w.closeup, lean*.54))
		}
	}
}

func (w *world) render(frame *gpu.Frame, f Floor) error {
	width, height := frame.Size()
	if width <= 0 || height <= 0 || w.renderer == nil {
		return nil
	}
	w.pose(f)
	cam := w.camera(float32(width) / float32(height))
	if f.Portrait {
		// Frame the current guide at eye level above the open journal.
		fr := w.frame()
		face := w.spot(0).Add(vec{Y: 1.585})
		cam = scene3d.NewPerspectiveCamera(face.Add(fr.turn(vec{X: .06, Y: .07, Z: .99})), .85, float32(width)/float32(height), .08, 105)
		if width < height {
			// Keep the eyes below the floating quest and leave the torso clear of the dialogue.
			face.Y = 1.17
			distance := max(float32(2.33), .79*float32(height)/float32(width))
			cam = scene3d.NewPerspectiveCamera(face.Add(fr.turn(vec{X: .04, Y: .16, Z: distance})), .85, float32(width)/float32(height), .08, 105)
		}
		cam.LookAt(face, vec{Y: 1})
	}
	w.renderer.SetViewport(float32(width), float32(height))
	if _, err := w.renderer.PrepareScene(cam); err != nil {
		return err
	}
	w.renderer.RecordShadows(frame)
	pass := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "Skyport"})
	pass.ClearColor(core.RGB(0x72caf6))
	pass.ClearDepth(1)
	w.renderer.DrawSky(pass)
	w.renderer.Draw(pass)
	pass.End()
	frame.Submit()
	return nil
}

func (w *world) tap(x, y, width, height float32, f Floor) {
	w.office = f.Office
	if w.room != f.Room {
		w.visit(f.Room)
	}
	if width <= 0 || height <= 0 || f.Menu {
		return
	}
	cam := w.camera(width / height)
	if f.Star {
		spot := starPosition(f.Room)
		p, _, ok := cam.WorldToScreen(spot.Add(vec{Y: .9}), width, height)
		if ok && math.Hypot(float64(x-p.X), float64(y-p.Y)) < float64(height*.095) {
			w.target = spot
			w.pending = -1
			return
		}
	}
	for i := range positions {
		if f.Names[i] == "" {
			continue
		}
		p := w.spot(i)
		foot, _, _ := cam.WorldToScreen(p, width, height)
		head, _, _ := cam.WorldToScreen(p.Add(vec{Y: 2.4}), width, height)
		if x > head.X-36 && x < head.X+36 && y >= head.Y-20 && y <= foot.Y+8 {
			w.approach(i)
			return
		}
	}
	ray := cam.ScreenRay(x, y, width, height)
	if ray.Dir.Y < -.01 {
		w.target = ray.At(-ray.Origin.Y / ray.Dir.Y)
		w.pending = -1
		w.travel, w.turn = false, false
	}
}

func (w *world) labels(d *core.Drawing, width, height float32, f Floor) {
	if width <= 0 || height <= 0 || f.Closeup || w.closeup > .15 {
		return
	}
	cam := w.camera(width / height)
	if f.Night {
		d.SetFillColor(core.RGBA(0x1d124f, .47)).FillRect(0, 0, width, height)
		for i := 0; i < 86; i++ {
			t := w.elapsed + float32(i)*17
			x := float32(i*211%1021)*width/1021 + 13*sin(t*.33)
			y := height * (1 - float32(math.Mod(float64(t), 14))/14)
			radius := float32(1 + i%4)
			d.SetFillColor(core.RGBA(0xffb850, .18)).BeginPath().RoundRect(x-radius*3, y-radius*3, radius*6, radius*6, radius*3).Fill()
			d.SetFillColor(core.RGB(0xffeb99)).BeginPath().RoundRect(x-radius, y-radius, 2*radius, 2*radius, radius).Fill()
		}
	}
	if f.Star {
		p, _, ok := cam.WorldToScreen(starPosition(f.Room).Add(vec{Y: .9}), width, height)
		if ok {
			d.Save().Translate(p.X, p.Y)
			for i := 0; i < 14; i++ {
				a := float32(i)*2.39 + w.elapsed
				r := height * (.035 + .033*sin(a*2.2))
				d.SetFillColor(core.RGB(0xfff2a9)).FillRect(cos(a)*r, sin(a)*r, 3, 3)
			}
			d.Restore()
		}
	}
	font := core.Font{Size: 14, Weight: core.FontWeightSemibold}
	for i := range positions {
		if f.Names[i] == "" {
			continue
		}
		pt, _, visible := cam.WorldToScreen(w.spot(i).Add(vec{Y: 2.31}), width, height)
		if !visible {
			continue
		}
		name := f.Names[i]
		if r := []rune(name); len(r) > 12 {
			name = string(r[:11]) + "…"
		}
		tw := float32(d.TextMetrics(name, font).Width)
		x, y := pt.X, pt.Y
		d.SetFillColor(core.RGBA(0x142543, .86)).BeginPath().RoundRect(x-tw/2-13, y-19, tw+26, 26, 13).Fill()
		d.SetFillColor(core.RGB(0xffffff)).FillText(name, x-tw/2, y, font)
		c := core.RGB(0xffda72)
		if i == f.Active {
			c = core.RGB(0x46ffcd)
		}
		if i == 0 || i == f.Selected || i == f.Active {
			d.Save().Translate(x, y-37+4*sin(w.elapsed*3)).Rotate(.785)
			d.SetFillColor(c).FillRect(-9, -9, 18, 18).SetFillColor(core.RGB(0x364369)).FillRect(-5, -5, 10, 10).Restore()
		}
	}
}

// View is the studio office. arrive reports the room the player walked into.
func View(cx *core.Scope, floor func() Floor, talk func(int), arrive func(room string)) core.Node {
	return stage(cx, "studio", floor, talk, arrive)
}

// Stage keeps one renderer while a player travels between locations. The
// software adapter uses a projected navigation chart instead of the GPU pass.
func Stage(cx *core.Scope, id string, floor func() Floor, talk func(int)) core.Node {
	return stage(cx, id, floor, talk, nil)
}

func stage(cx *core.Scope, id string, floor func() Floor, talk func(int), arrive func(string)) core.Node {
	w := &world{keys: input.NewActions(), arrive: arrive}
	cx.Untrack(func() { w.office = floor().Office; w.enter(floor().Room) })
	for _, key := range []string{"a", "d", "w", "s", "q", "e"} {
		w.keys.Bind(key, input.Key(key))
	}
	w.keys.Bind("talk", input.Key("f"))
	w.keys.Bind("jump", input.Key("space"))
	w.keys.Bind("map", input.Key("m"))
	w.keys.Bind("sprint", input.Key("shift"))
	w.keys.BindAxis("x", "a", "d")
	w.keys.BindAxis("z", "w", "s")
	w.keys.BindAxis("orbit", "q", "e")
	w.keys.WatchKeys(cx)
	frame := core.NewSignal(cx, 0)
	chart := core.NewSignal(cx, true)
	// Keep the illustrated portrait until the first drawable at this size is ready.
	painted := core.NewSignal(cx, false)
	// With the journal open, the software chart is static. Let the display
	// sleep and let the loop follow the OS lifecycle across backgrounding.
	loop := &gameloop.Loop{Rate: 60, OnDemand: true, Idle: func() bool { return chart.GetUntracked() && floor().Portrait }, Update: func(dt time.Duration) {
		f := floor()
		w.step(float32(dt.Seconds()), f, talk)
		frame.Set(frame.GetUntracked() + 1)
	}}
	loop.Run(cx)
	fill := core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}
	var width, height float32
	return core.View{Style: fill, Children: []core.Node{
		gpu.View(cx, gpu.ViewProps{Style: fill, TestID: id + "-gpu", DepthFormat: gpu.FormatDepth24Plus, RetainResources: true,
			OnResize:     func(int, int) { painted.Set(false) },
			OnSuspend:    func() { painted.Set(false) },
			OnDeviceLost: func(gpu.DeviceLostEvent) { painted.Set(false) },
			OnReady: func(dev *gpu.Device) {
				painted.Set(false)
				if dev.Adapter().API == gpu.APISoftware {
					chart.Set(true)
					return
				}
				if err := w.setup(cx, dev); err != nil {
					fmt.Printf("Skyport renderer: %v\n", err)
					chart.Set(true)
					return
				}
				chart.Set(false)
			},
			OnFrame: func(fr *gpu.Frame) {
				fw, fh := fr.Size()
				if chart.GetUntracked() || fw <= 0 || fh <= 0 || w.renderer == nil {
					return
				}
				if err := w.render(fr, floor()); err != nil {
					chart.Set(true)
					fmt.Printf("Skyport frame: %v\n", err)
					return
				}
				if !painted.GetUntracked() {
					painted.Set(true)
				}
			},
			OnError: func(err gpu.Error) { chart.Set(true); fmt.Printf("Skyport GPU: %v\n", err) },
		}),
		core.Canvas{Style: fill, TestID: id + "-floor", Label: "Skyport",
			OnPress: func(e core.PressEvent) { w.tap(float32(e.Position.X), float32(e.Position.Y), width, height, floor()) },
			Draw: func(d *core.Drawing, size core.Size) {
				_ = frame.Get()
				width, height = float32(size.Width), float32(size.Height)
				f := floor()
				if f.Portrait {
					return
				}
				if chart.Get() {
					w.chart(d, width, height, f)
				}
				w.labels(d, width, height, f)
			},
		},
		core.Show{When: func() bool { return floor().Portrait && (chart.Get() || !painted.Get()) }, Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				f := floor()
				size := min(core.Points(174), cx.Env().Window().Height*.21)
				return core.View{TestID: id + "-guide-art", Style: fill.Merge(core.Style{PointerEvents: core.PointerEventsNone, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: motion.Deep(), Gradients: []core.Gradient{core.RadialGradient(core.RGBA(0x51cacf, .36), core.Transparent)}}), Children: []core.Node{
					motion.Sky(motion.Gilt), motion.Portrait(f.Names[0], size),
				}}
			})
		}},
	}}
}

// The chart uses the same camera, ray picking and movement as the 3D view.
func (w *world) chart(d *core.Drawing, width, height float32, f Floor) {
	if width <= 0 || height <= 0 {
		return
	}
	cam := w.camera(width / height)
	// Match the panorama's 3:2 framing on the software adapter.
	wall := max(width, 1.5*height)
	d.Save().BeginPath().Rect(0, 0, width, height).Clip()
	d.DrawImageIn(motion.Artwork("harbor"), (width-wall)/2, (height-wall/1.5)/2, wall, wall/1.5)
	d.SetFillColor(core.RGBA(0x11263e, .53)).FillRect(0, 0, width, height).Restore()
	for i := -8; i <= 8; i++ {
		for j := -5; j <= 5; j++ {
			pt, _, ok := cam.WorldToScreen(vec{X: float32(i), Z: float32(j)}, width, height)
			if ok {
				d.SetFillColor(core.RGBA(0xffeac5, .54)).FillRect(pt.X, pt.Y, 3, 3)
			}
		}
	}
	portrait := func(id string, x, y, r float32) {
		d.Save().Translate(x, y)
		d.SetFillColor(motion.Gilt()).BeginPath().RoundRect(-r-2, -r-2, 2*r+4, 2*r+4, r+2).Fill()
		d.BeginPath().RoundRect(-r, -r, 2*r, 2*r, r).Clip()
		d.DrawImageIn(motion.Artwork(id), -r, -r, 2*r, 2*r).Restore()
	}
	actors := f.actors()
	portraits := map[string]string{"hire1": "scout", "hire2": "pilot", "hire3": "maker"}
	for i := range positions {
		if f.Names[i] == "" || w.closeup > .76 && i != w.focus {
			continue
		}
		p := w.spot(i)
		id := actors[i+1]
		if name := portraits[id]; name != "" {
			id = name
		}
		pt, _, ok := cam.WorldToScreen(p.Add(vec{Y: 1.23 + .29*w.closeup}), width, height)
		if ok {
			portrait(id, pt.X, pt.Y, 30+(min(width, height)*.24-30)*w.closeup)
		}
	}
	if w.closeup > .76 {
		return
	}
	if f.Star {
		p, _, _ := cam.WorldToScreen(starPosition(f.Room).Add(vec{Y: .9}), width, height)
		d.DrawImageIn(motion.Artwork("star"), p.X-33, p.Y-33, 66, 66)
	}
	pt, _, _ := cam.WorldToScreen(w.player.Add(vec{Y: .74 + w.height}), width, height)
	portrait("ceo", pt.X, pt.Y, 25)
}
