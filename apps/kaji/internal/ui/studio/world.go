// Package studio runs the Skyport campus. Only the daemon owns assignments.
package studio

import (
	"fmt"
	"github.com/yldm-ai/kaji/packages/protocol"
	"io/fs"
	"math"
	"runtime/debug"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	studioassets "github.com/yldm-ai/kaji-assets/runtime/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/city"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

var assets = studioassets.Files

type Floor struct {
	MapTitle string
	Level    int
	// Kind is the company type (protocol.StudioKinds) that names the rooms on the office screens; empty reads as a game studio.
	Kind string
	// Floors is the number of active floors in the company profile; zero reads as protocol.StudioFloors.
	Floors int
	// Hires is the number of specialist desks beside the lead's seat in each desk room (protocol.StudioProfile.Hires); zero reads as protocol.MaxStudioHires. The scene furnishes and seats only those.
	Hires int
	// Hints labels the first-person crosshair and object view in the screen's language.
	Hints AimHints
	// SeatLabels names the people's states for assistive technology in the screen's language.
	SeatLabels   SeatLabels
	WingOverview bool
	Wing         int
	// Rendered counts successful 3D frames while the live board is mounted, on the engine goroutine.
	Rendered *uint64
	// SceneClick lets the exposed canvas dismiss a browsing sidebar before picking a target.
	SceneClick                                 bool
	Room                                       string
	Names                                      [4]string
	Selected, Active                           int
	Menu                                       bool
	Portrait                                   bool
	Star, Spirit, Map, Closeup, Explore, Night bool
	Jump, Approach, Walk, Gate                 int
	Entry                                      int
	Crossing                                   city.Crossing
	// Office lays the rooms out around one hall instead of swapping a single set.
	Office bool
	// Crews holds every office room's people in the studio's room order when Office; nil when !Office. It is a pointer so Floor stays comparable for core.NewMemo: build a new array when anything changes and never mutate a published one.
	Crews                  *[12]Crew
	Board, Executive       string
	Accepted               [4]bool
	Company                bool
	Stages                 [len(protocol.StudioCycle)]bool
	Product                string
	Evening, Upper         bool
	FirstPerson            bool
	Lift                   int // 0 closed, 1 or 2 for the called car
	LiftDepart, LiftCancel bool
	Finish, Furniture      int
	HidePlants             bool
	// ControlRoom enables the elevated tactical 3D Central Control Room overview with floor-wide telemetry and dispatch beams.
	ControlRoom      bool
	FocusRoom        string
	FocusSeat        int
	SelectedEmployee string
	// CommandBeams is a pointer so Floor stays comparable for core.NewMemo.
	CommandBeams *[]CommandBeam
}

// Seat status values for Crew.SeatStatuses.
const (
	SeatIdle        = "idle"
	SeatWorking     = "working"
	SeatThinking    = "thinking"
	SeatAttention   = "attention"
	SeatError       = "error"
	SeatCelebrating = "celebrating"
)

// CommandBeam describes an animated 3D dispatch or transfer arc shown on the office floor.
type CommandBeam struct {
	ID       uint64
	FromRoom string  // "" or "@ceo" starts from the central executive hub
	ToRoom   string  // target room ID
	ToSeat   int     // -1 targets room center; 0..3 targets a specific seat
	Kind     string  // "command" | "dispatch" | "reassign" | "broadcast" | "approve"
	Duration float32 // seconds; <= 0 defaults to 3.0
}

// NewCommandBeams returns a comparable pointer for Floor.CommandBeams.
func NewCommandBeams(beams ...CommandBeam) *[]CommandBeam {
	if len(beams) == 0 {
		return nil
	}
	cp := make([]CommandBeam, len(beams))
	copy(cp, beams)
	return &cp
}

type activeBeam struct {
	beam  CommandBeam
	start float32
}

// Crew is who sits in one office room and what they are doing.
type Crew struct {
	Working      [4]bool
	SeatStatuses [4]string // "" | "idle" | "working" | "thinking" | "attention" | "error" | "celebrating"
	Reporting    bool      // The lead presenting the oldest outstanding sign-off at the executive desk.
	Job          string
	Report       ScreenReport
	Workload     Workload
	Looks        [4]int    // One-based wardrobe number. Zero uses the legacy identity.
	Employees    [4]string // Stable roster identity, independent of per-assignment conversation IDs.
	Room, Title  string    // Title = rooms[i].title(cx), localized
	Names        [4]string // 0 lead/receptionist, 1..3 hires; lounge: up to 4 resting bots
	Keys         [4]string // bot ID (lead, lounge bots) or session ID (hires); "" = empty seat
	Active       int       // -1 none, 0 lead, 1..3 hire
	Phase        string    // planning|building|reviewing|review|"" ; "rest" lounge; "reception" lobby
	NeedsYou     bool
}

type vec = math3d.Vec3
type world struct {
	level int
	// hires is Floor.Hires for the floor in view, which storey furnishes the plan for.
	hires                     int
	wing                      int
	roofView                  bool
	upper                     bool
	nextAim                   float32
	aimAction                 string
	seatUse                   *seatUse
	objectView                *objectView
	built                     *scenemodel.Built
	renderer                  *scenemodel.Renderer
	player, target            vec
	ride                      carriage
	yaw, orbit, gait, elapsed float32
	gaitSpeed, strideMix      float32
	walking                   bool
	closeup, height, jumpTime float32
	jumped, approached        int
	walkRequest, gateRequest  int
	streetMotion              func(float32, vec)
	toStreet                  func(city.Crossing)
	focus                     int
	room                      string
	pending                   int
	keys                      *input.Actions
	// signs are the office room signs as drawn last frame, nearest last, for taps.
	signs []signHit
	// In the office the player walks the corridors between rooms; travel is a trip a tab started.
	office, travel bool
	// singleSample is set once the device turns out to lack 4x MSAA, so the office view and renderer both drop to one sample.
	singleSample bool
	// prepassFailed records that the ambient occlusion prepass failed once, so the error is logged only once.
	prepassFailed bool
	arrive        func(room string)
	inspect       func(int)
	// uncovered reports whether a click at a point of the canvas reaches it rather than a panel above it; nil when nothing covers the canvas.
	uncovered func(x, y float32) bool
	// recheck names the people again shortly after a change of floor or size: panels are laid out only after the drawing, and a covered or minimized window pauses the clock that would do it.
	recheck          func()
	personScratch    []personHit
	nodes            []core.CanvasNode
	named            nameUpdate
	signScratch      []signEntry
	tagScratch       []tag
	callScratch      []callEntry
	orderScratch     []int
	truncCache       map[truncKey]string
	statusLabelCache map[statusLabelKey]string
	camScratch       scene3d.Camera
	frustumCached    bool
	frustumPos       vec
	frustumRot       math3d.Quat
	frustumProj      scene3d.Projection
	frustumVal       math3d.Frustum
	// Office mode state, owned by officescene.go, pose.go and officeplan.go.
	scn         *officeScene
	crowd       *crowd
	plan        *officePlan
	controlRoom bool
	beams       []activeBeam
	seenBeams   map[uint64]bool
	// view is what the last step showed of the player and the camera, and still how long neither has moved.
	view  sight
	still float32
	// steps counts the steps of the loop, and drawn is the count the last GPU frame showed.
	steps, drawn uint64
	// quiet is how long the portrait has shown the same people without a move.
	quiet float32
}

// The scene follows the player at liveRate. People and screens that only animate in place need restRate, as the city and the beach run, and each frame poses and skins the whole cast, so the rate is most of what an open office costs.
const (
	liveRate  = 60
	restRate  = 30
	restAfter = .4
	// portraitLive is how long the portrait beside a page moves after the page opened or its people changed. Then it is a picture, which costs nothing.
	portraitLive = 2
)

type sight struct {
	player, eye vec
	turn        math3d.Quat
	yaw, fovY   float32
}

func (s sight) near(o sight) bool {
	const e = 1e-3
	return s.player.Sub(o.player).Len() < e && s.eye.Sub(o.eye).Len() < e && absf(s.yaw-o.yaw) < e && absf(s.fovY-o.fovY) < e &&
		absf(s.turn.X-o.turn.X) < e && absf(s.turn.Y-o.turn.Y) < e && absf(s.turn.Z-o.turn.Z) < e && absf(s.turn.W-o.turn.W) < e
}

// pace returns the rate for the steps after one of dt: the full rate while the player, the camera or the lift moves, and for restAfter seconds more.
func (w *world) pace(dt float32, f Floor) int {
	cam := w.camera(1)
	now := sight{player: w.player, eye: cam.Pos, turn: cam.Rot, yaw: w.yaw, fovY: cam.Projection.FOVY}
	if f.Lift != 0 || w.jumpTime != 0 || !now.near(w.view) {
		w.still = 0
	} else {
		w.still += dt
	}
	w.view = now
	if w.still < restAfter {
		return liveRate
	}
	return restRate
}

// settle counts how long the portrait has been quiet, after pace.
func (w *world) settle(dt float32, f Floor) {
	if f.Portrait && w.still >= restAfter {
		w.quiet += dt
	} else {
		w.quiet = 0
	}
}

// due says whether a GPU frame has a new step to show, and counts it as shown. The display may ask more often than the loop steps, as while something else in the window moves.
func (w *world) due(painted bool) bool {
	if painted && w.steps == w.drawn {
		return false
	}
	w.drawn = w.steps
	return true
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

// Outdoor landmarks sit north of the promenade.
var district = frame{origin: vec{Z: -5}}

// The office rooms in the floor plan's order, row by row from the north.
var officeRooms = []string{"product", "design", "engineering", "launch", "data", "marketing", "support", "ops", "lobby", "security", "meeting", "lounge"}

// officeFrame places an office room's set at its centre on the floor plan.
func (layout *officeLayout) officeFrame(room string) (frame, bool) {
	r, ok := layout.room(room)
	if !ok {
		return frame{}, false
	}
	return r.frame(), true
}

func wrap(a float32) float32 { return float32(math.Remainder(float64(a), 2*math.Pi)) }

// officeRoom is the current room's layout when the player is on the office floor.
func (w *world) officeRoom() (*roomLayout, bool) {
	if !w.office {
		return nil, false
	}
	return w.storey().room(w.room)
}

func (w *world) frame() frame {
	if r, ok := w.officeRoom(); ok {
		return r.frame()
	}
	return district
}

// spot is where cast member i sits in the current room.
func (w *world) spot(i int) vec {
	if r, ok := w.officeRoom(); ok {
		return r.at(r.Seats[i].Pos)
	}
	return w.frame().at(positions[i].Add(vec{Z: 5}))
}

// doorway is where the player arrives in front of a room.
func (w *world) doorway() vec {
	if r, ok := w.officeRoom(); ok {
		return r.at(r.Doorway)
	}
	return w.frame().at(vec{X: -.6, Z: 8})
}

var leaders = map[string]string{
	"product": "mira", "design": "luna", "engineering": "ken", "launch": "luna", "meeting": "mira", "lounge": "ken",
	"lobby": "mira", "data": "ken", "marketing": "luna", "support": "mira", "ops": "ken", "security": "luna",
	"plaza": "mira", "archive": "ken", "guild": "luna", "observatory": "ken",
	"mill": "mira", "relay": "luna", "atelier": "ken",
}
var positions = [4]vec{{X: .52, Z: -1}, {X: -2.1, Z: -1.54}, {X: 2.18, Z: -1.19}, {X: -3.62, Z: -.91}}

// These events are separate from the non-negative character slots.
const (
	PickStar          = -2
	ToggleAtlas       = -3
	Department        = -4
	ProjectBoard      = -5
	CEOOffice         = -6
	LiftA             = -7
	LiftB             = -8
	LiftReady         = -9
	LiftTransfer      = -10
	LiftDone          = -11
	ToggleCamera      = -12
	ResumeFloor       = -13
	Playtest          = -14
	LiveBoard         = -15
	MeetingTable      = -16
	Library           = -17
	Operations        = -18
	ToggleControlRoom = -19
	EnterStreet       = -20
	EnterOffice       = -21
	LeaveOffice       = -22
)

func starPosition(room string) vec {
	// Each district places its beacon on a different part of the walkable plaza.
	switch room {
	case "plaza":
		return vec{X: 1.94, Z: 1.48}
	case "archive":
		return vec{X: -2.55, Z: 1.24}
	case "guild":
		return vec{X: 2.78, Z: 2.08}
	case "atelier":
		return vec{X: -2.26, Z: 2.34}
	case "observatory":
		return vec{X: 1.18, Z: .64}
	case "mill":
		return vec{X: -1.7, Z: .5}
	case "relay":
		return vec{X: 2.16, Z: 1.96}
	default:
		return vec{}
	}
}
func (w *world) enter(room string) {
	w.leaveObject()
	w.room = room
	w.closeup, w.height, w.jumpTime = 0, 0, 0
	w.gait, w.strideMix = 0, 0
	w.player = w.doorway()
	w.target = w.player
	w.orbit = w.frame().yaw
	w.yaw = w.frame().yaw + 2.95
	w.pending = -1
	w.travel = false
	if r, ok := w.officeRoom(); ok {
		// The player starts just inside the door, facing into the room.
		w.player = r.at(r.Inside)
		w.target = w.player
		w.yaw = math.Pi
		w.planner().route = nil
		w.snapCamera()
	}
}

// The atlas still brings the player directly to a district, while office trips follow corridors.
func (w *world) visit(room string) {
	w.leaveObject()
	r, ok := w.storey().room(room)
	if !ok || !w.office {
		w.enter(room)
		return
	}
	w.room = room
	w.pending = -1
	w.travel = true
	w.routeTo(r, r.at(r.Inside))
}

// Door signs and the directory both select immediately. Navigation continues independently.
func (w *world) walkInto(room string) {
	if _, ok := w.storey().room(room); !ok {
		return
	}
	w.visit(room)
	if w.arrive != nil {
		w.arrive(room)
	}
	if w.inspect != nil {
		w.inspect(Department)
	}
}

// signHit is a drawn room sign's or employee tag's screen rectangle.
type signHit struct {
	room           string
	seat           int // -1 for room/hub signs, 0..3 for employee tags
	x0, y0, x1, y1 float32
}

func (w *world) arrived() {
	w.player = w.target
	w.travel = false
	if w.office {
		// The view keeps its tilt; the player faces into the room.
		w.planner().route = nil
		w.yaw = math.Pi
		return
	}
	w.orbit = w.frame().yaw
	w.yaw = w.frame().yaw + 2.95
}

func prepareStage(office bool, capacity staffCapacity, upper bool) (*scenemodel.Built, error) {
	return prepareLevel(office, capacity, storey(upper), protocol.StudioKindGame)
}

// prepareLevel builds the scene of one storey for a company type (companyLook): a type other than a game studio gets its own lobby exhibits, lounge prop, posters and screen programs in place of the game studio's character art.
func prepareLevel(office bool, capacity staffCapacity, plan *officeLayout, company string) (*scenemodel.Built, error) {
	var files fs.FS = assets
	if set := activeAssets.Load(); set != nil {
		files = set.files
	}
	return prepareFrom(files, office, capacity, plan, company)
}

var (
	embeddedOfficeAssets = sync.OnceValue(func() *scenemodel.Assets { return scenemodel.NewAssets(assets) })
	embeddedCampusAssets = sync.OnceValue(func() *scenemodel.Assets { return scenemodel.NewAssets(streetFiles{assets}) })
	embeddedSceneDoc     = sync.OnceValue(func() *sceneformat.SceneDoc {
		data, err := assets.ReadFile("office.scene.yaml")
		if err != nil {
			panic(err)
		}
		doc, err := sceneformat.Parse(data)
		if err != nil {
			panic(err)
		}
		return doc
	})
)

func cloneObjectDocs(src []sceneformat.ObjectDoc) []sceneformat.ObjectDoc {
	if len(src) == 0 {
		return nil
	}
	out := make([]sceneformat.ObjectDoc, len(src))
	copy(out, src)
	for i := range out {
		if len(out[i].Children) > 0 {
			out[i].Children = cloneObjectDocs(out[i].Children)
		}
	}
	return out
}

func cloneSceneDoc(src *sceneformat.SceneDoc) *sceneformat.SceneDoc {
	dst := *src
	if src.Environment != nil {
		env := *src.Environment
		if src.Environment.Sky != nil {
			sky := *src.Environment.Sky
			env.Sky = &sky
		}
		if src.Environment.Fog != nil {
			fog := *src.Environment.Fog
			env.Fog = &fog
		}
		dst.Environment = &env
	}
	if len(src.Layers) > 0 {
		dst.Layers = make([]sceneformat.LayerDoc, len(src.Layers))
		copy(dst.Layers, src.Layers)
		for i := range dst.Layers {
			dst.Layers[i].Objects = cloneObjectDocs(dst.Layers[i].Objects)
		}
	}
	return &dst
}

func prepareFrom(files fs.FS, office bool, capacity staffCapacity, plan *officeLayout, company string) (*scenemodel.Built, error) {
	company = companyLook(company)
	upper := plan.level > 0
	embedded := files == assets
	var (
		doc *sceneformat.SceneDoc
		err error
	)
	if embedded {
		doc = cloneSceneDoc(embeddedSceneDoc())
	} else {
		data, rerr := fs.ReadFile(files, "office.scene.yaml")
		if rerr != nil {
			return nil, rerr
		}
		doc, err = sceneformat.Parse(data)
		if err != nil {
			return nil, err
		}
	}
	if office && upper {
		installAtriumExhibits(doc, company)
	}
	if office {
		furnishLounge(doc, company)
	} else {
		files = campusStreet(doc, files)
	}
	if err := capacity.expand(doc); err != nil {
		return nil, err
	}
	var stageAssets *scenemodel.Assets
	if embedded {
		if office {
			stageAssets = embeddedOfficeAssets()
		} else {
			stageAssets = embeddedCampusAssets()
		}
	} else {
		stageAssets = scenemodel.NewAssets(files)
	}
	if !office {
		if err := city.PrepareDayStreet(stageAssets, doc.Environment); err != nil {
			return nil, err
		}
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), stageAssets)
	if err != nil {
		return nil, err
	}
	shadeCast(built, (&world{office: office}).look())
	if office {
		sources := furnitureSources(built)
		if err := fitStorey(built, plan, company); err != nil {
			return nil, err
		}
		if err := addFurnitureDistance(built, sources); err != nil {
			return nil, err
		}
	} else if err := fitPromenade(built); err != nil {
		return nil, err
	}
	return built, nil
}

func (w *world) setup(cx *core.Scope, dev *gpu.Device, built *scenemodel.Built) error {
	w.scn = nil
	if w.crowd != nil {
		clear(w.crowd.rigs)
		clear(w.crowd.posed)
	}
	w.built = built
	var err error
	opts := w.rendererOptions()
	// Register the fixed geometry once. Picking and room lighting still use the complete scene.
	all := w.built.Drawables
	if w.office {
		w.built.Drawables = w.officeNodes().separateDisplays(w.built)
	} else {
		w.streetMotion, err = city.StreetMotion(built)
		if err != nil {
			return err
		}
	}
	w.renderer, err = scenemodel.NewRenderer(cx, dev, w.built, opts)
	w.built.Drawables = all
	if err != nil {
		return err
	}
	if got := w.renderer.SampleCount(); got != w.sampleCount() {
		// A renderer clamped to another sample count than the view's would draw nothing, so fall back to the chart instead of a blank stage.
		_ = w.renderer.Close()
		w.renderer = nil
		return fmt.Errorf("renderer draws %d samples per pixel, the view has %d", got, w.sampleCount())
	}
	w.setupOffice()
	return nil
}

func sin(v float32) float32 { return float32(math.Sin(float64(v))) }
func cos(v float32) float32 { return float32(math.Cos(float64(v))) }
func (w *world) setPerspectiveCamera(pos vec, fovY, aspect, near, far float32, target vec) *scene3d.Camera {
	cam := &w.camScratch
	cam.Pos = pos
	cam.Rot = math3d.QuatIdentity()
	cam.Projection = scene3d.PerspectiveProjection(fovY, aspect, near, far)
	cam.LayerMask = scene3d.LayerAll
	cam.LookAt(target, vec{Y: 1})
	return cam
}

func (w *world) cameraFrustum(cam *scene3d.Camera) math3d.Frustum {
	if w.frustumCached && w.frustumPos == cam.Pos && w.frustumRot == cam.Rot && w.frustumProj == cam.Projection {
		return w.frustumVal
	}
	f := cam.Frustum()
	w.frustumCached = true
	w.frustumPos = cam.Pos
	w.frustumRot = cam.Rot
	w.frustumProj = cam.Projection
	w.frustumVal = f
	return f
}

func (w *world) camera(aspect float32) *scene3d.Camera {
	if w.office {
		return w.officeCamera(aspect)
	}
	distance := float32(4.1)
	if aspect < 1 {
		distance += 6 * (1 - aspect)
	}
	if z := cos(w.orbit); z > 0 {
		distance = min(distance, (11.4-w.player.Z)/z)
	}
	side := vec{X: .56}
	eye := w.player.Add(side).Add(vec{X: sin(w.orbit) * distance, Y: 1.91, Z: cos(w.orbit) * distance})
	focus := w.player.Add(side).Add(vec{X: -sin(w.orbit) * 2, Y: 1.16, Z: -cos(w.orbit) * 2})
	if w.closeup > 0 {
		fr, to := w.frame(), w.spot(w.focus)
		mix := w.closeup * w.closeup * (3 - 2*w.closeup)
		eye = eye.Scale(1 - mix).Add(to.Add(fr.turn(vec{X: -.16, Y: 1.61, Z: 1.14})).Scale(mix))
		focus = focus.Scale(1 - mix).Add(to.Add(fr.turn(vec{X: .045, Y: 1.47})).Scale(mix))
	}
	return w.setPerspectiveCamera(eye, .92, aspect, .08, 105, focus)
}

// approach walks to cast member i: in the office to the seat's talking spot, around the furniture.
func (w *world) approach(i int) {
	w.pending = i
	w.travel = false
	if r, ok := w.officeRoom(); ok {
		w.routeTo(r, r.at(r.Seats[i].Approach))
		return
	}
	w.target = w.frame().at(positions[i].Add(vec{X: -.76, Z: 5 + 1.63}))
}

// Only this sequence can cross the closed perimeter into a car.
type carriage struct {
	car                int
	stop               vec
	boarding, trip     float32
	ready, transferred bool
}

const doorTime = float32(.42)
const liftOpenAt = float32(1.35)

func (w *world) stepLift(dt float32, f Floor, talk func(int)) {
	r := &w.ride
	if r.car == 0 {
		w.callLift(f.Lift - 1)
		*r = carriage{car: f.Lift, stop: w.target}
		w.pending = -1
		w.travel = true
		w.height, w.jumpTime = 0, 0
	}
	if w.travel {
		w.walking = w.officeWalk(dt)
		if w.walking {
			return
		}
		w.arrived()
		w.yaw = 0
	}
	const walkTime = float32(.78)
	const turnTime = float32(.38)
	const exitAt = liftOpenAt + doorTime
	const end = exitAt + walkTime
	inside := r.stop
	inside.Z = layout.Terrace.Min[1] + .84
	walk := func(a, b vec, t float32) {
		prev := w.player
		w.player = a.Add(b.Sub(a).Scale(min(1, max(0, t))))
		w.target = w.player
		distance := w.player.Sub(prev).Len()
		w.walking = distance > 0
		if w.walking {
			w.stride(distance, b.Sub(a).Len()/walkTime)
		}
	}
	if !r.ready {
		r.boarding += dt
		walk(r.stop, inside, (r.boarding-doorTime)/walkTime)
		w.yaw = math.Pi * smooth(min(1, max(0, (r.boarding-doorTime-walkTime)/turnTime)))
		if r.boarding >= doorTime+walkTime+turnTime {
			r.ready = true
			talk(LiftReady)
		}
		return
	}
	w.walking = false
	if !f.LiftDepart && !f.LiftCancel {
		return
	}
	if f.LiftCancel {
		r.trip = max(r.trip, exitAt)
	}
	r.trip += dt
	if !f.LiftCancel && !r.transferred && r.trip >= .93 {
		r.transferred = true
		talk(LiftTransfer)
	}
	if r.trip >= exitAt {
		walk(inside, r.stop, (r.trip-exitAt)/walkTime)
	}
	if r.trip >= end {
		w.player = r.stop
		w.target = r.stop
		w.walking = false
		w.ride = carriage{}
		talk(LiftDone)
	}
}

const (
	jumpHeight = .28
	jumpLoad   = .10
	jumpAir    = .48
	jumpEnd    = jumpLoad + jumpAir + .18
)

// Sample the same ballistic arc at every frame rate. Ignore repeats until the feet have settled.
func (w *world) advanceJump(dt float32, request bool) {
	if w.jumpTime == 0 && !request {
		return
	}
	w.jumpTime += dt
	if w.jumpTime >= jumpEnd {
		w.jumpTime = 0
	}
	u := max(0, min(1, (w.jumpTime-jumpLoad)/jumpAir))
	w.height = jumpHeight * 4 * u * (1 - u)
}

func (w *world) syncBeams(f Floor) {
	if f.CommandBeams != nil {
		if w.seenBeams == nil {
			w.seenBeams = map[uint64]bool{}
		}
		for _, b := range *f.CommandBeams {
			if b.ID == 0 || w.seenBeams[b.ID] || b.ToRoom == "" {
				continue
			}
			w.seenBeams[b.ID] = true
			if b.Duration <= 0 {
				b.Duration = 3.0
			}
			w.beams = append(w.beams, activeBeam{beam: b, start: w.elapsed})
		}
	}
	if len(w.beams) == 0 {
		return
	}
	keep := w.beams[:0]
	for _, ab := range w.beams {
		dur := ab.beam.Duration
		if dur <= 0 {
			dur = 3.0
		}
		if w.elapsed-ab.start < dur {
			keep = append(keep, ab)
		}
	}
	w.beams = keep
}

func (w *world) step(dt float32, f Floor, talk func(int)) {
	w.office = f.Office
	w.hires = f.Hires
	w.controlRoom = f.ControlRoom
	if w.level != f.Level || w.upper != f.Upper || w.wing != f.Wing {
		w.level = f.Level
		w.wing = f.Wing
		w.upper = f.Upper
		w.crowd = nil
		w.signs = nil
		w.leaveObject()
		if w.ride.car == 0 {
			w.enter(f.Room)
		}
	}
	if w.ride.car == 0 && !f.ControlRoom && w.room != f.Room {
		w.visit(f.Room)
	}
	w.elapsed += dt
	w.syncBeams(f)
	defer func() {
		if f.FirstPerson && (!w.walking || w.travel || f.Lift != 0) {
			w.planner().walkSpeed = 0
		}
		if w.walking {
			w.strideMix = min(1, w.strideMix+dt*8)
		} else {
			w.strideMix = max(0, w.strideMix-dt*7)
		}
	}()
	w.keys.Step()
	if !w.office || f.Menu || f.Lift != 0 || f.Closeup || w.keys.Axis("x") != 0 || w.keys.Axis("z") != 0 || w.keys.JustPressed("jump") || w.jumped != f.Jump || w.approached != f.Approach || w.seatTaken(f) {
		w.leaveObject()
	} else if w.objectView != nil || w.sitting() {
		if w.keys.JustPressed("talk") {
			w.leaveObject()
			return
		}
	}
	if f.Closeup {
		w.focus = f.Selected
		w.closeup = min(1, w.closeup+dt*3.8)
	} else {
		w.closeup = max(0, w.closeup-dt*4.7)
	}
	if w.office {
		w.officeView(dt, f)
	}
	if !w.office || f.Menu || f.Lift != 0 || f.Portrait || f.Closeup || w.keys.JustPressed("camera") || w.keys.JustPressed("map") || w.keys.JustPressed("talk") || w.keys.JustPressed("jump") || w.keys.Axis("x") != 0 || w.keys.Axis("z") != 0 {
		w.roofView = false
	} else if w.keys.JustPressed("roof") {
		w.roofView = !w.roofView
	}
	if w.office && !f.Menu && w.keys.JustPressed("camera") {
		talk(ToggleCamera)
		return
	}
	if (f.Map || (!f.Menu && f.Explore)) && w.keys.JustPressed("map") {
		talk(ToggleAtlas)
		return
	}
	if w.office && f.Lift != 0 {
		w.stepLift(dt, f, talk)
		return
	}
	if w.ride.car != 0 {
		if w.ride.boarding > 0 {
			w.player = w.ride.stop
			w.target = w.player
		}
		w.ride = carriage{}
	}
	request := w.keys.JustPressed("jump") || w.jumped != f.Jump
	w.jumped = f.Jump
	w.advanceJump(dt, request && !f.Menu && !f.Closeup && !f.Portrait)
	if f.ControlRoom && w.office {
		w.walking = false
		w.target = w.player
		w.pending = -1
		w.travel = false
		w.planner().route = nil
		return
	}
	if f.Menu && w.office && w.travel {
		w.walking = w.officeWalk(dt)
		if !w.walking {
			w.arrived()
		}
		return
	}
	if f.Menu {
		if !w.office {
			w.travel = false
		}
		w.walking = false
		w.target = w.player
		w.pending = -1
		if w.office {
			w.planner().route = nil
		}
		return
	}
	if f.Walk != w.walkRequest {
		if !w.office {
			w.startWalk(f.Walk - w.walkRequest)
		} else if f.Level == 0 && f.Wing == 0 {
			w.pending = -1
			w.clickFloor(officeExit())
			w.travel = true
		}
		w.walkRequest = f.Walk
	}
	if f.Gate != w.gateRequest {
		if !w.office && w.room == "plaza" {
			w.pending, w.travel = -1, true
			w.target = vec{X: -.8, Z: streetGate}
			if f.Gate < w.gateRequest {
				w.target = vec{Z: officeGate}
			}
		}
		w.gateRequest = f.Gate
	}
	if w.approached != f.Approach {
		w.approached = f.Approach
		w.approach(0)
	}
	if f.Star && w.player.Sub(starPosition(f.Room)).Len() < .59 && w.height < .9 {
		talk(PickStar)
	}
	if w.office {
		w.officeStep(dt, f, talk)
		return
	}
	if spin := float32(w.keys.Axis("orbit")); spin != 0 {
		w.orbit += spin * dt * 1.6
	}
	w.orbit = wrapAngle(w.orbit)
	x, z := float32(w.keys.Axis("x")), float32(w.keys.Axis("z"))
	if x != 0 || z != 0 {
		w.pending = -1
		w.travel = false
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
	w.promenadeTarget(dt)
	delta := w.nextPavingPoint().Sub(w.player)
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
		w.crossDistrict()
		if gate := w.campusExit(); gate != 0 {
			w.travel, w.walking = false, false
			w.target = w.player
			if gate == EnterStreet {
				w.toStreet(city.Crossing{Offset: w.player.X, Orbit: w.orbit})
			} else {
				talk(gate)
			}
			return
		}
		w.yaw = float32(math.Atan2(float64(delta.X), float64(delta.Z)))
		w.stride(stride, speed)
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
}

// officeStep moves the player on the office floor: keys and clicks slide along walls, trips and approaches follow routes, and walking into a room makes it the current one.
func (w *world) officeStep(dt float32, f Floor, talk func(int)) {
	x, z := float32(w.keys.Axis("x")), float32(w.keys.Axis("z"))
	if x != 0 || z != 0 {
		// Any movement key takes over from a trip or an approach.
		w.pending = -1
		w.travel = false
		w.planner().route = nil
		w.target = w.player.Add(vec{X: x*cos(w.orbit) + z*sin(w.orbit), Z: z*cos(w.orbit) - x*sin(w.orbit)})
	}
	// A one-floor company has nowhere for the lift to go.
	if w.keys.JustPressed("talk") && f.ActiveFloors() > 1 && w.player.Z >= layout.Bounds.Max[1]-1.0 && w.player.Z <= layout.Bounds.Max[1] && absf(w.player.X-liftCenter()) <= 2.6 {
		w.callLift(nearestLift(w.player.X))
	} else if w.keys.JustPressed("talk") && f.FirstPerson && w.useObject(w.camera(1).ScreenRay(.5, .5, 1, 1), f) {
		return
	} else if w.keys.JustPressed("talk") && w.storey().roomAt(w.player) == w.room {
		// Talk to the nearest person in this room only.
		nearest, pick := float32(math.MaxFloat32), -1
		for i := range positions {
			if dist := w.spot(i).Sub(w.player).Len(); f.Names[i] != "" && dist < nearest {
				pick, nearest = i, dist
			}
		}
		if pick >= 0 {
			w.approach(pick)
		}
	}
	w.walking = w.officeWalk(dt)
	if f.Level == 0 && f.Wing == 0 && w.player.Sub(officeExit()).Len() < .65 {
		w.walking, w.travel, w.pending = false, false, -1
		w.target = w.player
		w.planner().route = nil
		talk(LeaveOffice)
		return
	}
	if f.FirstPerson && (x != 0 || z != 0) {
		w.target = w.player
	}
	if !w.walking {
		if w.pending == LiftA || w.pending == LiftB {
			event := w.pending
			w.pending = -1
			w.yaw = 0
			if w.player.Sub(w.target).Len() < .05 {
				talk(event)
			}
		} else if w.travel {
			w.arrived()
			w.sitDown(f)
		} else if w.pending >= 0 {
			i := w.pending
			w.pending = -1
			if r, ok := w.officeRoom(); ok {
				w.yaw = r.Seats[i].ApproachYaw
			}
			if f.Names[i] != "" {
				talk(i)
			}
		}
	}
	// Walking into another room makes it the current room; in a corridor the last room stays.
	if !w.travel {
		if room := w.storey().roomAt(w.player); room != "" && room != w.room {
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

func (w *world) render(frame *gpu.Frame, f Floor) error {
	width, height := frame.Size()
	if width <= 0 || height <= 0 || w.renderer == nil {
		return nil
	}
	defer w.timeFrame(time.Now())
	w.pose(f)
	w.sceneMode(f)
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
	w.poseOffice(f, cam)
	if f.Office {
		w.cullOffice(cam)
		if err := w.syncReports(f); err != nil {
			return err
		}
	}
	w.renderer.SetViewport(float32(width), float32(height))
	stats, err := w.renderer.PrepareScene(cam)
	if err != nil {
		return err
	}
	w.logStats(stats)
	w.renderer.RecordShadows(frame)
	// The depth prepass feeds the office's ambient occlusion; without environment SSAO (campus) it only binds an unoccluded texture.
	if err := w.renderer.RecordDepthPrepass(frame); err != nil && !w.prepassFailed {
		// The renderer has already bound an unoccluded texture, so the frame still draws, just without ambient occlusion.
		w.prepassFailed = true
		fmt.Printf("Skyport ambient occlusion: %v\n", err)
	}
	pass := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "Skyport"})
	bg, sky := uint32(0x72caf6), true
	if c, ok := w.officeClear(); ok && ((!f.FirstPerson && w.planner().pitch >= overheadMin) || f.Evening) {
		bg, sky = c, false
	}
	pass.ClearColor(core.RGB(bg))
	pass.ClearDepth(1)
	if sky {
		w.renderer.DrawSky(pass)
	}
	w.renderer.Draw(pass)
	pass.End()
	frame.Submit()
	return nil
}

func (w *world) tap(x, y, width, height float32, f Floor) {
	if w.roofView {
		w.roofView = false
		return
	}
	w.office = f.Office
	if width <= 0 || height <= 0 || f.Office && (f.Lift != 0 || f.Closeup || f.Portrait) {
		return
	}
	if f.Menu {
		if !f.Office || !f.SceneClick || w.inspect == nil {
			return
		}
		w.inspect(ResumeFloor)
		f.Menu = false
	}
	if !f.ControlRoom && w.room != f.Room {
		w.visit(f.Room)
	}
	cam := w.camera(width / height)
	if w.office {
		if w.objectView != nil || (w.sitting() && overStandUp(x, y, width)) {
			w.leaveObject()
			return
		}
		w.leaveObject()
		if s, ok := w.signAt(x, y); ok {
			if f.ControlRoom && s.seat >= 0 {
				if w.arrive != nil {
					w.arrive(s.room)
				}
				if w.inspect != nil {
					w.inspect(s.seat)
				}
				return
			}
			switch s.room {
			case "@lift":
				if f.ActiveFloors() > 1 && !f.ControlRoom {
					w.callLift(nearestLift(w.player.X))
				}
			case "@board":
				if w.inspect != nil {
					w.inspect(ProjectBoard)
				}
			case "@ceo":
				if w.inspect != nil {
					w.inspect(floorDesk(w.level))
				}
			default:
				if f.ControlRoom {
					if w.arrive != nil {
						w.arrive(s.room)
					}
					if w.inspect != nil {
						w.inspect(Department)
					}
				} else {
					w.walkInto(s.room)
				}
			}
			return
		}
	}
	if f.Office && f.Crews != nil && w.inspect != nil {
		people := w.people(cam, width, height, f)
		if i := personAt(people, x, y); i >= 0 {
			room, seat := people[i].room, people[i].seat
			if f.ControlRoom {
				if w.arrive != nil {
					w.arrive(room)
				}
				w.inspect(seat)
				return
			}
			if room != w.room {
				w.visit(room)
				if w.arrive != nil {
					w.arrive(room)
				}
			}
			w.inspect(seat)
			return
		}
	}
	if f.ControlRoom {
		return
	}
	if f.Star {
		spot := starPosition(f.Room)
		p, _, ok := cam.WorldToScreen(spot.Add(vec{Y: .9}), width, height)
		if ok && math.Hypot(float64(x-p.X), float64(y-p.Y)) < float64(height*.095) {
			w.target = spot
			if !w.office {
				w.travel = false
			}
			w.pending = -1
			if w.office {
				w.planner().route = nil
			}
			return
		}
	}
	for i := range positions {
		if f.Names[i] == "" {
			continue
		}
		p, top, reach := w.spot(i), float32(2.4), float32(36)
		if w.office {
			// The office looks down from far away: hit the person where the pose put them, as wide as they look.
			var head float32
			p, _, head = w.cast(i, f)
			top = head + .3
		}
		foot, _, front := cam.WorldToScreen(p, width, height)
		if f.FirstPerson && (!front || p.Sub(w.player).Len() > 6) {
			continue
		}
		head, _, _ := cam.WorldToScreen(p.Add(vec{Y: top}), width, height)
		if w.office {
			reach = max(14, (foot.Y-head.Y)*.4)
		}
		if x > head.X-reach && x < head.X+reach && y >= head.Y-20 && y <= foot.Y+8 {
			w.approach(i)
			return
		}
	}
	ray := cam.ScreenRay(x, y, width, height)
	if w.office && w.useObject(ray, f) {
		return
	}
	// A level gaze can hit a door without intersecting the ground.
	if f.Office && ray.Dir.Z > .001 && w.player.Z <= layout.Bounds.Max[1] {
		t := (layout.Terrace.Min[1] - ray.Origin.Z) / ray.Dir.Z
		hit := ray.At(t)
		if t > 0 && hit.Y >= 0 && (!f.FirstPerson || t <= 8) {
			if hit.Y <= 2.65 && absf(hit.X-liftCenter()) <= 2.3 {
				if f.ActiveFloors() > 1 {
					w.callLift(nearestLift(hit.X))
				}
				return
			}
			if hit.Y <= 2.35 && absf(hit.X-terraceCenter(0).X) <= terraceHalfWidth() {
				w.pending = -1
				w.travel = false
				w.clickFloor(terraceCenter(layout.Terrace.Min[1] + 1.6))
				return
			}
		}
	}
	if ray.Dir.Y < -.01 {
		goal := ray.At(-ray.Origin.Y / ray.Dir.Y)
		if f.FirstPerson && goal.Sub(w.player).Len() > 12 {
			return
		}
		w.pending = -1
		w.travel = false
		if w.office {
			w.clickFloor(goal)
		} else {
			w.target = goal
		}
	}
}

// View is the studio office. arrive reports the room the player walked into.
func View(cx *core.Scope, floor func() Floor, talk func(int), arrive func(room string), controls ...core.Node) core.Node {
	return stage(cx, "studio", floor, talk, arrive, nil, controls...)
}

// Stage keeps one renderer while a player travels between locations. The
// software adapter uses a projected navigation chart instead of the GPU pass.
func Stage(cx *core.Scope, id string, floor func() Floor, talk func(int), arrive func(string), toStreet func(city.Crossing)) core.Node {
	return stage(cx, id, floor, talk, arrive, toStreet)
}

func stage(cx *core.Scope, id string, floor func() Floor, talk func(int), arrive func(string), toStreet func(city.Crossing), controls ...core.Node) core.Node {
	w := &world{toStreet: toStreet, keys: input.NewActions(), arrive: arrive, inspect: talk}
	cx.Untrack(func() {
		w.office = floor().Office
		w.upper = floor().Upper
		w.level = floor().Level
		w.hires = floor().Hires
		w.walkRequest, w.gateRequest = floor().Walk, floor().Gate
		w.enter(floor().Room)
		if !w.office && w.room == "plaza" {
			switch floor().Entry {
			case EnterStreet:
				c := floor().Crossing
				w.player, w.orbit, w.yaw = vec{X: c.Offset, Z: streetGate + .6}, c.Orbit, c.Orbit+math.Pi
			case LeaveOffice:
				w.player = vec{X: -.6, Z: officeGate - 1.2}
			}
			w.target = w.player
		}
	})
	for _, key := range []string{"a", "d", "w", "s", "q", "e"} {
		w.keys.Bind(key, input.Key(key))
	}
	w.keys.Bind("talk", input.Key("f"))
	w.keys.Bind("jump", input.Key("space"))
	w.keys.Bind("map", input.Key("m"))
	w.keys.Bind("camera", input.Key("v"))
	w.keys.Bind("roof", input.Key("r"))
	w.keys.Bind("sprint", input.Key("shift"))
	w.keys.BindAxis("x", "a", "d")
	w.keys.BindAxis("z", "w", "s")
	w.keys.BindAxis("orbit", "q", "e")
	// The office camera zooms continuously with + and -, with or without shift.
	w.keys.Bind("zoomin", input.Key("="), input.Key("+"))
	w.keys.Bind("zoomout", input.Key("-"), input.Key("_"))
	w.keys.WatchKeys(cx)
	frame := core.NewSignal(cx, 0)
	chart := core.NewSignal(cx, true)
	opening := core.NewSignal(cx, w.office)
	var elapsed, fade float32
	ready := false
	// Keep the illustrated portrait until the first drawable at this size is ready.
	painted := core.NewSignal(cx, false)
	samples := core.NewSignal(cx, w.sampleCount())
	revision := watchLiveAssets(cx)
	level := core.NewMemo(cx, func() *officeLayout { revision.Get(); return floor().storey() })
	// A company with fewer specialist desks gets a scene built without the spare desks and chairs.
	hires := core.NewMemo(cx, func() int { return floor().ActiveHires() })
	// The company type furnishes and paints the office, so changing it builds the scene again.
	company := core.NewMemo(cx, func() string { return companyLook(floor().Kind) })
	var reserved staffCapacity
	capacity := core.NewMemo(cx, func() staffCapacity {
		reserved = reserved.grow(floor())
		return reserved
	})
	// With the journal open, the software chart is static. Let the display
	// sleep and let the loop follow the OS lifecycle across backgrounding.
	// A gpu.View renders on every display frame, so without MatchDisplayToRate a 120 Hz display draws each step twice.
	var loop *gameloop.Loop
	loop = &gameloop.Loop{Rate: liveRate, OnDemand: true, MatchDisplayToRate: true, AllowDisplaySleep: true, Idle: func() bool {
		return floor().Portrait && (chart.GetUntracked() || painted.GetUntracked() && w.quiet >= portraitLive)
	}, Update: func(dt time.Duration) {
		f := floor()
		if opening.GetUntracked() {
			elapsed += float32(dt.Seconds())
			if ready {
				fade += float32(dt.Seconds()) / .32
				if fade >= 1 || cx.Env().ReduceMotion() {
					opening.Set(false)
				}
			}
		}
		w.step(float32(dt.Seconds()), f, talk)
		loop.Rate = w.pace(float32(dt.Seconds()), f)
		w.settle(float32(dt.Seconds()), f)
		w.steps++
		frame.Set(frame.GetUntracked() + 1)
	}}
	loop.Run(cx)
	motion.RestWhileAway(cx, loop)
	var posed Floor
	cx.Effect(func() {
		// The floor is made anew whenever an agent does something, mostly with the same people in it.
		f := floor()
		if f.Portrait == posed.Portrait && f.Room == posed.Room && f.Names == posed.Names && f.Active == posed.Active {
			return
		}
		posed = f
		w.quiet = 0
		loop.MarkDirty()
	})
	fill := core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}
	var width, height float32
	canvas := &core.Ref{}
	w.uncovered = func(x, y float32) bool {
		at, ok := canvas.Bounds()
		if !ok {
			return false
		}
		_, ok = canvas.HitTest(core.Point{X: at.Origin.X + core.Points(x), Y: at.Origin.Y + core.Points(y)})
		return ok
	}
	rechecking := false
	w.recheck = func() {
		if rechecking {
			return
		}
		rechecking = true
		// In cx rather than in the drawing, whose next run would stop the timer.
		cx.Run(func() {
			cx.AfterFunc(nodeInterval*1000*time.Millisecond, func() {
				rechecking = false
				w.named.ready = false
				frame.Set(frame.GetUntracked() + 1)
			})
		})
	}
	root := core.View{Style: fill, OnWheel: func(e core.WheelEvent) bool {
		if e.Phase != core.GestureEnded && e.Phase != core.GestureCancelled {
			w.scroll(float32(e.Delta.Y))
		}
		return true
	}, OnPan: w.drag, OnPinch: w.pinch, OnRotation: w.rotate, Children: []core.Node{
		// A gpu.View fixes its sample count when it mounts, so the view is mounted again with one sample when the device lacks 4x MSAA.
		core.Dynamic(func(vcx *core.Scope) core.Node {
			revision.Get()
			pool := capacity.Get()
			upper, look := level.Get().staffed(hires.Get()), company.Get()
			var generation int
			// loaded is the device of a scene whose first frame has not been drawn yet.
			var loaded *gpu.Device
			// load builds the scene of a new device. The first frame starts it, as there is none while nobody can see the window: behind a locked screen or after a start in the background the scene would hold gigabytes for nothing.
			var load func()
			fallback := func() { generation++; chart.Set(true); opening.Set(false) }
			// A lost device calls OnReady again, which builds the scene anew, so the view keeps no copies of its textures and buffers in memory.
			return gpu.View(vcx, gpu.ViewProps{Style: fill, TestID: id + "-gpu", DepthFormat: gpu.FormatDepth24Plus, SampleCount: samples.Get(),
				OnResize:  func(int, int) { painted.Set(false) },
				OnSuspend: func() { painted.Set(false) },
				OnDeviceLost: func(gpu.DeviceLostEvent) {
					generation++
					load = nil
					painted.Set(false)
					// Its resources went with the device.
					w.renderer = nil
				},
				OnReady: func(dev *gpu.Device) {
					generation++
					load = nil
					painted.Set(false)
					if dev.Adapter().API == gpu.APISoftware {
						fallback()
						return
					}
					if got := render3d.ClampSampleCount(dev, w.sampleCount()); got != w.sampleCount() {
						w.singleSample = true
						samples.Set(w.sampleCount())
						return
					}
					office := w.office
					current := generation
					install := func(scene *scenemodel.Built, err error) {
						if current != generation {
							return
						}
						if err == nil {
							previousLevel, previousUpper, previousHires := w.level, w.upper, w.hires
							w.level, w.upper, w.hires = upper.level, upper.level > 0, upper.hires
							w.crowd = nil
							err = w.setup(vcx, dev, scene)
							w.level, w.upper, w.hires = previousLevel, previousUpper, previousHires
						}
						if err != nil {
							fmt.Printf("Skyport renderer: %v\n", err)
							fallback()
							return
						}
						loaded = dev
						chart.Set(false)
					}
					load = func() {
						if current != generation {
							return
						}
						if opening.GetUntracked() && !ready || activeAssets.Load() != nil {
							// Decode and assemble a private CPU scene. Only the live view may upload it to its GPU device.
							go func() {
								scene, err := prepareLevel(office, pool, upper, look)
								vcx.Post(func() { install(scene, err) })
							}()
							return
						}
						install(prepareLevel(office, pool, upper, look))
					}
				},
				OnFrame: func(fr *gpu.Frame) {
					if start := load; start != nil {
						load = nil
						// After this frame, which must not wait for the scene.
						vcx.Post(start)
					}
					fw, fh := fr.Size()
					if chart.GetUntracked() || fw <= 0 || fh <= 0 || w.renderer == nil {
						return
					}
					if !w.due(painted.GetUntracked()) {
						return
					}
					view := floor()
					if err := w.render(fr, view); err != nil {
						fallback()
						fmt.Printf("Skyport frame: %v\n", err)
						return
					}
					if view.Rendered != nil {
						(*view.Rendered)++
					}
					if !painted.GetUntracked() {
						ready = true
						painted.Set(true)
					}
					if dev := loaded; dev != nil {
						loaded = nil
						// Loading leaves gigabytes behind, mostly copies of the textures that the GPU has once it finished this frame. Go would collect them only after the app allocated as much again.
						go func() {
							dev.WaitIdle()
							debug.FreeOSMemory()
						}()
					}
				},
				OnError: func(err gpu.Error) { fallback(); fmt.Printf("Skyport GPU: %v\n", err) },
			})
		}),
		core.Canvas{Style: fill, TestID: id + "-floor", Label: "Skyport", Ref: canvas,
			OnAccessibilityAction: func(e core.CanvasActionEvent) { w.pressPerson(e.NodeID, width, height, floor()) },
			OnPress:               func(e core.PressEvent) { w.tap(float32(e.Position.X), float32(e.Position.Y), width, height, floor()) },
			Draw: func(d *core.Drawing, size core.Size) {
				_ = frame.Get()
				width, height = float32(size.Width), float32(size.Height)
				f := floor()
				if f.Portrait || (opening.Get() && !ready) {
					return
				}
				if chart.Get() {
					w.chart(d, width, height, f)
				}
				w.labels(d, width, height, f)
				w.namePeople(d, width, height, f)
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
	if id == "studio" {
		root.Children = append(root.Children, core.Show{When: func() bool { return floor().MapTitle != "" && !floor().Menu }, Then: func(cx *core.Scope) core.Node {
			gold := func() core.Color { return core.RGB(0xffda88) }
			hoveredRoom := core.NewSignal(cx, "")
			title := func() string {
				if room := hoveredRoom.Get(); room != "" {
					if c, ok := floor().crewFor(room); ok {
						return c.Title
					}
				}
				return floor().MapTitle
			}
			return core.Dynamic(func(cx *core.Scope) core.Node {
				l := floor().storey()
				nodes := []core.Node{
					core.Canvas{Style: core.Style{Width: core.Pt(MinimapWidth), Height: core.Pt(MinimapHeight), PointerEvents: core.PointerEventsNone}, Draw: func(d *core.Drawing, size core.Size) { _ = frame.Get(); w.drawMinimap(d, floor()) }},
					core.View{OnPress: func(core.PressEvent) { talk(ToggleAtlas) }, Style: core.Style{Position: core.Absolute, Top: core.Pt(35), Bottom: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0)}},
					motion.Button{TestID: "studio-map", LabelFunc: func() string { return floor().MapTitle }, OnPress: func(core.PressEvent) { talk(ToggleAtlas) }, Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Height: core.Pt(35), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(0, 14)}, Children: []core.Node{theme.Icon(lucide.Map, 16, gold), theme.Textf(title, 14, ui.Semibold, gold), core.View{Style: core.Style{FlexGrow: 1}}, theme.Text("M", 12, ui.Semibold, gold), theme.Icon(lucide.ChevronRight, 14, gold)}},
				}
				for _, r := range l.Rooms {
					x, y := mapPoint(l, r.Center[0], r.Center[1])
					nodes = append(nodes, core.View{Role: core.RoleButton, TestID: "studio-pin-" + r.ID,
						OnMouseEnter: func(core.MouseEvent) { hoveredRoom.Set(r.ID) },
						OnMouseLeave: func(core.MouseEvent) {
							if hoveredRoom.Get() == r.ID {
								hoveredRoom.Set("")
							}
						},
						LabelFunc: func() string { c, _ := floor().crewFor(r.ID); return c.Title }, OnPress: func(core.PressEvent) { w.walkInto(r.ID) }, Style: core.Style{Position: core.Absolute, Left: core.Pt(core.Points(x - 16)), Top: core.Pt(core.Points(y - 13)), Width: core.Pt(32), Height: core.Pt(26), CornerRadius: 7, Hover: &core.Style{Background: core.RGBA(0xffffff, .18)}}})
				}
				return core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(16), CornerRadius: 16, Background: core.RGBA(0x0b1a31, .96)}, StyleFunc: func() core.Style { return core.Style{Top: core.Pt(max(15, cx.Env().TitleBar().Top+4))} }, Children: nodes}
			})
		}})
	}
	root.Children = append(root.Children, controls...)
	root.Children = append(root.Children, core.Show{When: opening.Get, Then: func(cx *core.Scope) core.Node {
		return core.Canvas{TestID: id + "-loading", Style: fill, StyleFunc: func() core.Style {
			_ = frame.Get()
			return core.Style{Opacity: core.Alpha(1 - smooth(min(1, fade)))}
		}, Draw: func(d *core.Drawing, size core.Size) {
			t := float32(0)
			if !cx.Env().ReduceMotion() {
				_ = frame.Get()
				t = elapsed
			}
			drawOpening(d, size, t)
		}}
	}})
	return root
}

// frustumClassifyAABB returns -1 if b is completely outside f, +1 if completely inside, and 0 if intersecting.
func frustumClassifyAABB(f math3d.Frustum, b math3d.AABB) int {
	if !f.IntersectsAABB(b) {
		return -1
	}
	for _, plane := range f.Planes {
		nx := b.Max.X
		if plane.Normal.X >= 0 {
			nx = b.Min.X
		}
		ny := b.Max.Y
		if plane.Normal.Y >= 0 {
			ny = b.Min.Y
		}
		nz := b.Max.Z
		if plane.Normal.Z >= 0 {
			nz = b.Min.Z
		}
		if plane.SignedDist(vec{X: nx, Y: ny, Z: nz}) < 0 {
			return 0
		}
	}
	return 1
}

func (w *world) cullOffice(cam *scene3d.Camera) {
	frustum := w.cameraFrustum(cam)
	// Reject rigid props before the renderer walks every vertex for shadow and draw bounds.
	// Reproject every frame so an orbit or elevator ride can immediately bring a prop back.
	s := w.officeNodes()
	const farSq = float32(36 * 36)
	const nearSq = float32(30 * 30)
	camPos := cam.Pos
	for gi := range s.rigidGroups {
		g := &s.rigidGroups[gi]
		cls := frustumClassifyAABB(frustum, g.box)
		if cls < 0 {
			for i := g.start; i < g.end; i++ {
				n := s.rigid[i]
				if lod := s.rigidCull[i].lod; lod != nil && lod.far.Enabled {
					lod.far.SetEnabled(false)
				}
				if n.Enabled {
					n.SetEnabled(false)
				}
			}
			continue
		}
		if cls > 0 {
			for i := g.start; i < g.end; i++ {
				n := s.rigid[i]
				entry := &s.rigidCull[i]
				enabled := true
				if lod := entry.lod; lod != nil {
					distSq := entry.center.Sub(camPos).LenSq()
					if distSq > farSq {
						lod.distant = true
					} else if distSq < nearSq {
						lod.distant = false
					}
					if lod.distant != lod.far.Enabled {
						lod.far.SetEnabled(lod.distant)
					}
					enabled = !lod.distant
				}
				if n.Enabled != enabled {
					n.SetEnabled(enabled)
				}
			}
			continue
		}
		for i := g.start; i < g.end; i++ {
			n := s.rigid[i]
			entry := &s.rigidCull[i]
			enabled := frustum.IntersectsAABB(entry.box)
			if lod := entry.lod; lod != nil {
				distSq := entry.center.Sub(camPos).LenSq()
				if distSq > farSq {
					lod.distant = true
				} else if distSq < nearSq {
					lod.distant = false
				}
				far := enabled && lod.distant
				if far != lod.far.Enabled {
					lod.far.SetEnabled(far)
				}
				enabled = enabled && !lod.distant
			}
			if n.Enabled != enabled {
				n.SetEnabled(enabled)
			}
		}
	}
	if len(s.rigidDynamic) > 0 {
		margin := vec{X: 2, Y: 2, Z: 2}
		for _, i := range s.rigidDynamic {
			n := s.rigid[i]
			entry := &s.rigidCull[i]
			box := n.LocalBounds.Transform(n.WorldMatrix())
			box.Min = box.Min.Sub(margin)
			box.Max = box.Max.Add(margin)
			enabled := frustum.IntersectsAABB(box)
			if lod := entry.lod; lod != nil {
				distSq := box.Center().Sub(camPos).LenSq()
				if distSq > farSq {
					lod.distant = true
				} else if distSq < nearSq {
					lod.distant = false
				}
				far := enabled && lod.distant
				if far != lod.far.Enabled {
					lod.far.SetEnabled(far)
				}
				enabled = enabled && !lod.distant
			}
			if n.Enabled != enabled {
				n.SetEnabled(enabled)
			}
		}
	}
}
