package studio

import (
	"cmp"
	"fmt"
	"github.com/yldm-ai/kaji/packages/protocol"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
)

type signMeta struct {
	room      string
	title     string
	headcount int
	needsYou  bool
	dot       core.Color
}

type signEntry struct {
	c     signMeta
	pt    math3d.Vec2
	depth float32
}

type callEntry struct {
	room string
	pt   math3d.Vec2
}

var headcountLabels = [5]string{"", "  1", "  2", "  3", "  4"}

type screenProjector struct {
	vp            math3d.Mat4
	width, height float32
	halfW, halfH  float32
}

func newScreenProjector(cam *scene3d.Camera, width, height float32) screenProjector {
	return screenProjector{vp: cam.ViewProj(), width: width, height: height, halfW: width * 0.5, halfH: height * 0.5}
}

func (sp screenProjector) project(p vec) (math3d.Vec2, float32, bool) {
	clip := sp.vp.MulVec4(p.Vec4(1))
	if clip.W <= 1e-6 {
		return math3d.Vec2{}, 0, false
	}
	invW := 1 / clip.W
	ndcX := clip.X * invW
	ndcY := clip.Y * invW
	ndcZ := clip.Z * invW
	sx := (ndcX + 1) * sp.halfW
	sy := (1 - ndcY) * sp.halfH
	inView := ndcX >= -1 && ndcX <= 1 && ndcY >= -1 && ndcY <= 1 && ndcZ >= 0 && ndcZ <= 1
	return math3d.Vec2{X: sx, Y: sy}, ndcZ, inView
}

func (sp screenProjector) anchor(p vec) (math3d.Vec2, float32, bool) {
	pt, depth, ok := sp.project(p)
	if !ok || pt.X < 0 || pt.X > sp.width || pt.Y < 0 || pt.Y > sp.height {
		return pt, depth, false
	}
	return pt, depth, true
}

type truncKey struct {
	name     string
	maxRunes int
}

func (w *world) truncateCached(name string, maxRunes int) string {
	if len(name) <= maxRunes {
		return name
	}
	key := truncKey{name: name, maxRunes: maxRunes}
	if w.truncCache != nil {
		if got, ok := w.truncCache[key]; ok {
			return got
		}
	}
	got := truncateLabel(name, maxRunes)
	if w.truncCache == nil {
		w.truncCache = make(map[truncKey]string, 32)
	} else if len(w.truncCache) >= 256 {
		clear(w.truncCache)
	}
	w.truncCache[key] = got
	return got
}

func truncateLabel(name string, maxRunes int) string {
	if len(name) <= maxRunes {
		return name
	}
	if utf8.RuneCountInString(name) <= maxRunes {
		return name
	}
	cut := 0
	count := 0
	for i := range name {
		if count == maxRunes-1 {
			cut = i
			break
		}
		count++
	}
	return name[:cut] + "…"
}

func (w *world) labels(d *core.Drawing, width, height float32, f Floor) {
	if w.roofView {
		w.signs = nil
		return
	}
	if width <= 0 || height <= 0 || f.Closeup || w.closeup > .15 {
		return
	}
	if w.objectView != nil {
		w.objectHint(d, width, f.Hints)
		return
	}
	if w.sitting() {
		defer w.objectHint(d, width, f.Hints)
	}
	cam := w.camera(width / height)
	defer w.aimHint(d, cam, width, height, f)
	if f.Night {
		d.SetFillColor(core.RGBA(0x1d124f, .47)).BeginPath().Rect(0, 0, width, height).Fill()
		var fx, fy, fr [86]float32
		for i := range 86 {
			t := w.elapsed + float32(i)*17
			fx[i] = float32(i*211%1021)*width/1021 + 13*sin(t*.33)
			fy[i] = height * (1 - float32(math.Mod(float64(t), 14))/14)
			fr[i] = float32(1 + i%4)
		}
		d.SetFillColor(core.RGBA(0xffb850, .18)).BeginPath()
		for i := range 86 {
			r := fr[i]
			d.RoundRect(fx[i]-r*3, fy[i]-r*3, r*6, r*6, r*3)
		}
		d.Fill()
		d.SetFillColor(core.RGB(0xffeb99)).BeginPath()
		for i := range 86 {
			r := fr[i]
			d.RoundRect(fx[i]-r, fy[i]-r, 2*r, 2*r, r)
		}
		d.Fill()
	}
	sp := newScreenProjector(cam, width, height)
	if f.Star {
		p, _, ok := sp.project(starPosition(f.Room).Add(vec{Y: .9}))
		if ok {
			d.Save().Translate(p.X, p.Y).SetFillColor(core.RGB(0xfff2a9)).BeginPath()
			for i := 0; i < 14; i++ {
				a := float32(i)*2.39 + w.elapsed
				r := height * (.035 + .033*sin(a*2.2))
				d.Rect(cos(a)*r, sin(a)*r, 3, 3)
			}
			d.Fill().Restore()
		}
	}
	if w.officeLabelsWith(d, sp, f) {
		return
	}
	font := core.Font{Size: 14, Weight: core.FontWeightSemibold}
	for i := range positions {
		if f.Names[i] == "" {
			continue
		}
		pt, _, visible := sp.project(w.spot(i).Add(vec{Y: 2.31}))
		if !visible {
			continue
		}
		name := w.truncateCached(f.Names[i], 12)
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
			d.SetFillColor(c).BeginPath().Rect(-9, -9, 18, 18).Fill()
			d.SetFillColor(core.RGB(0x364369)).BeginPath().Rect(-5, -5, 10, 10).Fill().Restore()
		}
	}
}

// The chart uses the same camera, ray picking and movement as the 3D view.
func (w *world) chart(d *core.Drawing, width, height float32, f Floor) {
	if width <= 0 || height <= 0 {
		return
	}
	cam := w.camera(width / height)
	sp := newScreenProjector(cam, width, height)
	if w.officeChartWith(d, sp, f) {
		return
	}
	d.Save().BeginPath().Rect(0, 0, width, height).Clip()
	drawWaterfront(d, width, height)
	d.SetFillColor(core.RGBA(0x11263e, .53)).BeginPath().Rect(0, 0, width, height).Fill().Restore()
	// Project the same continuous pavement and its inlaid route on software adapters.
	center := campusIndex(f.Room)
	d.SetFillColor(core.RGBA(0xffeac5, .54)).BeginPath()
	for i := max(0, center-1); i <= min(len(promenade)-1, center+1); i++ {
		origin := float32(i-center) * campusPitch
		for x := -campusPitch / 2; x < campusPitch/2; x++ {
			for z := 0; z <= 8; z++ {
				pt, _, ok := sp.project(vec{X: origin + float32(x), Z: float32(z)})
				if ok {
					d.Rect(pt.X, pt.Y, 3, 3)
				}
			}
		}
	}
	d.Fill()
	d.SetFillColor(core.RGBA(0xffd581, .9)).BeginPath()
	for i := max(0, center-1); i <= min(len(promenade)-1, center+1); i++ {
		origin := float32(i-center) * campusPitch
		for x := -campusPitch / 2; x < campusPitch/2; x++ {
			for n := range 4 {
				pt, _, ok := sp.project(vec{X: origin + float32(x) + float32(n)*.25, Z: 2.45})
				if ok {
					d.Rect(pt.X-2, pt.Y-2, 4, 4)
				}
			}
		}
	}
	d.Fill()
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
		pt, _, ok := sp.project(p.Add(vec{Y: 1.23 + .29*w.closeup}))
		if ok {
			portrait(id, pt.X, pt.Y, 30+(min(width, height)*.24-30)*w.closeup)
		}
	}
	if w.closeup > .76 {
		return
	}
	if f.Star {
		if p, _, ok := sp.project(starPosition(f.Room).Add(vec{Y: .9})); ok {
			d.DrawImageIn(motion.Artwork("star"), p.X-33, p.Y-33, 66, 66)
		}
	}
	pt, _, _ := sp.project(w.player.Add(vec{Y: .74 + w.height}))
	portrait("ceo", pt.X, pt.Y, 25)
}

// Headcount is how many of the room's four seats are taken.
func (c Crew) Headcount() int {
	n := 0
	for _, name := range c.Names {
		if name != "" {
			n++
		}
	}
	return n
}

// Dot is the colour of a room's status dot: amber when it needs the CEO, violet while the lead plans or reviews, cyan while the team builds and grey otherwise.
func (c Crew) Dot() core.Color {
	switch {
	case c.Phase == "stopped":
		return core.RGB(0xff6b60)
	case c.NeedsYou:
		return core.RGB(0xffb648)
	case c.Phase == "planning" || c.Phase == "reviewing":
		return core.RGB(0xb995ff)
	case c.Phase == "building":
		return core.RGB(0x46e3ff)
	}
	return core.RGB(0x8a94aa)
}

// SeatStatusColor returns the telemetry colour for a per-seat live state.
func SeatStatusColor(status string) core.Color {
	switch status {
	case SeatWorking:
		return core.RGB(0x46f0c8)
	case SeatThinking:
		return core.RGB(0xb995ff)
	case SeatAttention:
		return core.RGB(0xffb648)
	case SeatError:
		return core.RGB(0xff6b60)
	case SeatCelebrating:
		return core.RGB(0xffe066)
	default:
		return core.RGB(0x8a94aa)
	}
}

func (c Crew) resolvedSeatStatus(n int) string {
	if n < 0 || n >= len(c.Names) || c.Names[n] == "" {
		return ""
	}
	if c.SeatStatuses[n] != "" {
		return c.SeatStatuses[n]
	}
	if c.Phase == "stopped" {
		return SeatError
	}
	if c.NeedsYou && n == 0 {
		return SeatAttention
	}
	if c.Phase == "planning" || c.Phase == "reviewing" {
		if n == 0 || c.Active == n {
			return SeatThinking
		}
	}
	if c.Phase == "building" && (c.Working[n] || c.Active == n) {
		return SeatWorking
	}
	return SeatIdle
}

// The room signs use the same icons as the studio's room tabs.
var roomIcons = map[string]func() *core.SVG{
	"@board": lucide.NotebookPen, "@ceo": lucide.Crown, "@lift": lucide.ArrowRight,
	"lobby": lucide.ConciergeBell, "product": lucide.NotebookPen, "design": lucide.Palette, "engineering": lucide.Hammer,
	"launch": lucide.Rocket, "data": lucide.ChartLine, "marketing": lucide.Megaphone, "support": lucide.Headset,
	"ops": lucide.Server, "security": lucide.ShieldCheck, "meeting": lucide.Presentation, "lounge": lucide.Coffee,
}

// stationIcons gives each company type (protocol.StudioKinds) an icon for every room on every floor, indexed by level. The scene is shared, so only the glyph follows what the room does for that type: a software company never shows a gamepad over its demo room.
var stationIcons = map[string]map[string][protocol.StudioFloors]func() *core.SVG{
	protocol.StudioKindGame: {
		"lobby":       {lucide.ConciergeBell, lucide.Workflow, lucide.Workflow, lucide.Image, lucide.Rocket},
		"product":     {lucide.Gamepad2, lucide.NotebookPen, lucide.Cpu, lucide.Film, lucide.ShieldCheck},
		"design":      {lucide.Palette, lucide.PencilRuler, lucide.Palette, lucide.Palette, lucide.Image},
		"engineering": {lucide.Monitor, lucide.Cpu, lucide.CodeXml, lucide.Box, lucide.CodeXml},
		"launch":      {lucide.Rocket, lucide.Rocket, lucide.Server, lucide.Rocket, lucide.Rocket},
		"data":        {lucide.ChartColumn, lucide.ScanSearch, lucide.Gauge, lucide.Gauge, lucide.ChartLine},
		"marketing":   {lucide.Megaphone, lucide.BookOpen, lucide.Hammer, lucide.Workflow, lucide.Megaphone},
		"support":     {lucide.UserCheck, lucide.User, lucide.Smartphone, lucide.Pencil, lucide.Headset},
		"ops":         {lucide.Boxes, lucide.CalendarClock, lucide.Boxes, lucide.Boxes, lucide.Server},
		"security":    {lucide.ShieldCheck, lucide.ShieldCheck, lucide.Network, lucide.Headset, lucide.Shield},
		"meeting":     {lucide.Presentation, lucide.Presentation, lucide.Monitor, lucide.Mic, lucide.Presentation},
		"lounge":      {lucide.Coffee, lucide.Gamepad2, lucide.Gamepad2, lucide.Presentation, lucide.Gamepad2},
	},
	protocol.StudioKindSoftware: {
		"lobby":       {lucide.ConciergeBell, lucide.Kanban, lucide.Workflow, lucide.Images, lucide.Rocket},
		"product":     {lucide.MonitorPlay, lucide.ClipboardList, lucide.Network, lucide.PencilRuler, lucide.ListChecks},
		"design":      {lucide.BookOpen, lucide.PenTool, lucide.Component, lucide.LayoutDashboard, lucide.Store},
		"engineering": {lucide.SquareTerminal, lucide.Compass, lucide.CodeXml, lucide.Brush, lucide.TestTube},
		"launch":      {lucide.Rocket, lucide.Route, lucide.Server, lucide.Sparkles, lucide.Rocket},
		"data":        {lucide.ChartColumn, lucide.ScanSearch, lucide.Gauge, lucide.Lightbulb, lucide.ChartLine},
		"marketing":   {lucide.Megaphone, lucide.FileText, lucide.Wrench, lucide.Video, lucide.Megaphone},
		"support":     {lucide.UserCheck, lucide.LifeBuoy, lucide.Smartphone, lucide.PenLine, lucide.Headset},
		"ops":         {lucide.Boxes, lucide.CalendarClock, lucide.GitBranch, lucide.FolderOpen, lucide.Activity},
		"security":    {lucide.ShieldCheck, lucide.ClipboardCheck, lucide.Lock, lucide.AudioLines, lucide.Scale},
		"meeting":     {lucide.Presentation, lucide.Presentation, lucide.GitMerge, lucide.Mic, lucide.Presentation},
		"lounge":      {lucide.Coffee, lucide.Lightbulb, lucide.Users, lucide.MonitorPlay, lucide.FlaskConical},
	},
	protocol.StudioKindAgency: {
		"lobby":       {lucide.ConciergeBell, lucide.Handshake, lucide.Workflow, lucide.Images, lucide.Send},
		"product":     {lucide.Projector, lucide.Target, lucide.Globe, lucide.Gem, lucide.FileCheck},
		"design":      {lucide.Award, lucide.Lightbulb, lucide.SquareCode, lucide.Brush, lucide.BookImage},
		"engineering": {lucide.FlaskConical, lucide.Sparkles, lucide.CodeXml, lucide.Box, lucide.TestTube},
		"launch":      {lucide.Rocket, lucide.CalendarDays, lucide.Plug, lucide.Clapperboard, lucide.Send},
		"data":        {lucide.ChartColumn, lucide.Users, lucide.Gauge, lucide.Shapes, lucide.ChartPie},
		"marketing":   {lucide.Megaphone, lucide.BookOpen, lucide.Wrench, lucide.Camera, lucide.Megaphone},
		"support":     {lucide.UserCheck, lucide.LifeBuoy, lucide.Smartphone, lucide.Type, lucide.Headset},
		"ops":         {lucide.Boxes, lucide.CalendarClock, lucide.Server, lucide.FolderOpen, lucide.Briefcase},
		"security":    {lucide.ShieldCheck, lucide.ClipboardCheck, lucide.Accessibility, lucide.AudioLines, lucide.BadgeCheck},
		"meeting":     {lucide.Presentation, lucide.Presentation, lucide.GitMerge, lucide.Mic, lucide.Handshake},
		"lounge":      {lucide.Coffee, lucide.PencilRuler, lucide.Puzzle, lucide.Projector, lucide.MessageSquareText},
	},
	protocol.StudioKindContent: {
		"lobby":       {lucide.ConciergeBell, lucide.Newspaper, lucide.Clapperboard, lucide.Images, lucide.Send},
		"product":     {lucide.Ticket, lucide.NotebookPen, lucide.Workflow, lucide.Film, lucide.FileSearch},
		"design":      {lucide.Library, lucide.LayoutTemplate, lucide.Layers, lucide.Brush, lucide.Tv},
		"engineering": {lucide.Video, lucide.Clapperboard, lucide.Scissors, lucide.Box, lucide.ListChecks},
		"launch":      {lucide.Rocket, lucide.CalendarDays, lucide.Radio, lucide.Sparkles, lucide.Send},
		"data":        {lucide.ChartColumn, lucide.Users, lucide.Gauge, lucide.SwatchBook, lucide.ChartLine},
		"marketing":   {lucide.Megaphone, lucide.PenLine, lucide.Wrench, lucide.Camera, lucide.Megaphone},
		"support":     {lucide.UserCheck, lucide.LifeBuoy, lucide.Smartphone, lucide.Captions, lucide.MessagesSquare},
		"ops":         {lucide.Boxes, lucide.CalendarClock, lucide.Server, lucide.FolderOpen, lucide.Tv},
		"security":    {lucide.ShieldCheck, lucide.ClipboardCheck, lucide.Copyright, lucide.AudioLines, lucide.Scale},
		"meeting":     {lucide.Presentation, lucide.NotebookPen, lucide.Scissors, lucide.Mic, lucide.Ticket},
		"lounge":      {lucide.Coffee, lucide.Lightbulb, lucide.Radio, lucide.Popcorn, lucide.Users},
	},
}

// StationIcon keeps the floor signs and the directory in sync. An unknown company type reads as a game studio.
func StationIcon(kind, id string, level int) func() *core.SVG {
	icons, ok := stationIcons[kind]
	if !ok {
		icons = stationIcons[protocol.StudioKindGame]
	}
	if id == "@ceo" && level > 0 && level < protocol.StudioFloors {
		return icons["lobby"][level]
	}
	if row, ok := icons[id]; ok && level >= 0 && level < len(row) {
		return row[level]
	}
	return roomIcons[id]
}

// KindIcon is the Studio's own icon for a company type: a gamepad for a game studio and an office building for every other type.
func KindIcon(kind string) func() *core.SVG {
	if gameKind(kind) {
		return lucide.Gamepad2
	}
	return lucide.Building
}

// screenAnchor projects a world point and reports whether it is in front of the camera and inside the view; labels anchored anywhere else are skipped.
func screenAnchor(cam *scene3d.Camera, p vec, width, height float32) (math3d.Vec2, float32, bool) {
	pt, depth, ok := cam.WorldToScreen(p, width, height)
	if !ok || pt.X < 0 || pt.X > width || pt.Y < 0 || pt.Y > height {
		return pt, depth, false
	}
	return pt, depth, true
}

// crewFor is the office crew of a room.
func (f Floor) crewFor(room string) (Crew, bool) {
	if f.Crews == nil {
		return Crew{}, false
	}
	for _, c := range f.Crews {
		if c.Room == room {
			f.vacateHidden(&c)
			return c, true
		}
	}
	return Crew{}, false
}

// vacateHidden empties the seats past the company's specialist desks, which have no furniture, so nothing labels, poses or seats anyone there.
func (f Floor) vacateHidden(c *Crew) {
	if r, ok := f.storey().room(c.Room); ok {
		c.vacate(r.seatsFor(f.ActiveHires()))
	}
}

// person is one occupied seat as the overlay sees it: where the person is on the floor, which way they face and whether they stand.
type person struct {
	seat     int
	name     string
	pos      vec
	yaw      float32
	standing bool
}

// roomPeopleBuf places the named seats of a room into a stack-allocated array without heap allocations.
func roomPeopleBuf(r *roomLayout, c Crew, names [4]string) ([4]person, int) {
	c.Names = names
	var goal *[3]float32
	switch leadErrand(r, c) {
	case errandReport:
		at := reportTarget(r)
		goal = &at
	case errandCall:
		goal = r.Call
	case errandPresent:
		goal = r.Present
	}
	var out [4]person
	n := 0
	for i, name := range names {
		if name == "" {
			continue
		}
		p := person{seat: i, name: name, pos: r.at(r.Seats[i].Pos), yaw: r.Seats[i].Yaw}
		if i == 0 && goal != nil {
			p.pos, p.yaw, p.standing = r.at([2]float32{goal[0], goal[1]}), goal[2], true
		}
		out[n] = p
		n++
	}
	return out, n
}

// roomPeople places the named seats of a room. The lead stands where leadErrand sends them (at the door while the room needs the CEO, at the board while a desk team plans or reviews), matching the office poses.
func roomPeople(r *roomLayout, c Crew, names [4]string) []person {
	buf, n := roomPeopleBuf(r, c, names)
	if n == 0 {
		return nil
	}
	out := make([]person, n)
	copy(out, buf[:n])
	return out
}

// livePeopleBuf is livePeople backed by a stack array to avoid per-room heap allocations.
func (w *world) livePeopleBuf(r *roomLayout, c Crew, names [4]string) ([4]person, int) {
	buf, n := roomPeopleBuf(r, c, names)
	for i := range n {
		if sp, ok := w.crewSpot(r.ID, buf[i].seat); ok {
			buf[i].pos, buf[i].standing = sp.Pos, sp.Standing
		}
	}
	return buf, n
}

// livePeople is roomPeople with each person moved to where this frame's pose put them, so tags follow a lead walking to the board or the door.
func (w *world) livePeople(r *roomLayout, c Crew, names [4]string) []person {
	buf, n := w.livePeopleBuf(r, c, names)
	if n == 0 {
		return nil
	}
	out := make([]person, n)
	copy(out, buf[:n])
	return out
}

// tagHeight is where a name tag floats above a seated or standing person.
func tagHeight(standing bool) float32 {
	if standing {
		return 2.31
	}
	return 1.82
}

// roomDistance is how far a floor point is from a room's rectangle.
func roomDistance(r *roomLayout, p vec) float32 {
	dx := max(0, float32(math.Abs(float64(p.X-r.Center[0])))-r.Half[0])
	dz := max(0, float32(math.Abs(float64(p.Z-r.Center[1])))-r.Half[1])
	return float32(math.Hypot(float64(dx), float64(dz)))
}

// nearbyRoom is the room other than the current one closest to the player, if it is within reach of a name tag.
func nearbyRoom(f Floor, player vec, reach float32) string {
	layout := f.storey()
	best, room := reach, ""
	for i := range layout.Rooms {
		r := &layout.Rooms[i]
		if r.ID == f.Room {
			continue
		}
		if d := roomDistance(r, player); d <= best {
			best, room = d, r.ID
		}
	}
	return room
}

// officeLabels draws the office floor's signs and name tags in place of the single-room name tags. It reports whether it drew them.
func (w *world) officeLabels(d *core.Drawing, cam *scene3d.Camera, width, height float32, f Floor) bool {
	return w.officeLabelsWith(d, newScreenProjector(cam, width, height), f)
}

func (w *world) officeLabelsWith(d *core.Drawing, sp screenProjector, f Floor) bool {
	width, height := sp.width, sp.height
	w.signs = w.signs[:0]
	if !f.Office || f.Crews == nil {
		return false
	}
	floorPlan := f.storey()
	if f.FirstPerson {
		// Restrict eye-level labels to nearby colleagues. Distant signs otherwise overlap at the horizon.
		if f.Lift != 0 {
			return true
		}
		if r, ok := floorPlan.room(f.Room); ok {
			c, _ := f.crewFor(f.Room)
			tags := w.tagScratch[:0]
			buf, n := w.livePeopleBuf(r, c, f.Names)
			for i := range n {
				p := buf[i]
				if p.pos.Sub(w.player).LenSq() <= 36 {
					tags = w.addTagVP(d, sp, tags, f.Room, p, false, p.seat == f.Active)
				}
			}
			w.spreadTagsBuf(tags)
			for _, t := range tags {
				if t.y > 85 {
					w.drawTag(d, t)
				}
			}
			w.tagScratch = tags
		}
		return true
	}
	if len(w.beams) > 0 {
		w.drawCommandBeams(d, sp, f)
	}
	if f.ControlRoom {
		w.drawControlReticle(d, sp, f)
	}
	signs := w.signScratch[:0]
	for idx := range f.Crews {
		c := &f.Crews[idx]
		r, ok := floorPlan.room(c.Room)
		if !ok {
			continue
		}
		if r.Call != nil {
			at := r.at3([3]float32{-1.2, 1.5, -2.35})
			if pt, _, visible := sp.anchor(at); visible {
				edge, _, _ := sp.project(at.Add(vec{X: 1.27}))
				half := absf(edge.X - pt.X)
				w.signs = append(w.signs, signHit{room: r.ID, seat: -1, x0: pt.X - half, y0: pt.Y - half*.32, x1: pt.X + half, y1: pt.Y + half*.32})
			}
		}
		if pt, depth, ok := sp.anchor(r.at3(r.Sign)); ok {
			signs = append(signs, signEntry{
				c:     signMeta{room: c.Room, title: c.Title, headcount: c.Headcount(), needsYou: c.NeedsYou, dot: c.Dot()},
				pt:    pt,
				depth: depth,
			})
		}
	}
	top := f.ActiveFloors()
	var liftTitle string
	if f.Lift == 0 && top > 1 {
		if f.Upper {
			liftTitle = fmt.Sprintf("%dF  ↕  1–%dF", max(2, f.Level+1), top)
		} else if top == 2 {
			liftTitle = "1F ↑ 2F"
		} else if top <= 5 {
			liftTitle = [6]string{"", "", "1F ↑ 2F", "1F ↑ 2–3F", "1F ↑ 2–4F", "1F ↑ 2–5F"}[top]
		} else {
			liftTitle = fmt.Sprintf("1F ↑ 2–%dF", top)
		}
	}
	hubs := [3]struct {
		id, title string
		at        vec
	}{
		{"@lift", liftTitle, vec{X: liftCenter(), Y: 2.92, Z: layout.Bounds.Max[1]}},
		{"@board", f.Board, vec{X: 1.85, Y: .24, Z: -1.42}},
		{"@ceo", f.Executive, vec{X: -2.86, Y: .4, Z: .16}},
	}
	for _, hub := range hubs {
		if hub.title != "" {
			if pt, depth, ok := sp.anchor(hub.at); ok {
				c := Crew{Room: hub.id, Title: hub.title}
				signs = append(signs, signEntry{
					c:     signMeta{room: hub.id, title: hub.title, dot: c.Dot()},
					pt:    pt,
					depth: depth,
				})
			}
		}
	}
	// Keep each row within the width of the central aisle.
	if f.Board != "" {
		var previous math3d.Vec2
		for i, approved := range f.approvals() {
			level := f.Level
			id := ""
			if f.Company {
				id, level = protocol.StudioCycle[i].Room, f.StageLevel(i)
			} else {
				id = [...]string{"product", "design", "engineering", "launch"}[i]
			}
			if i%5 == 0 {
				previous = math3d.Vec2{}
			}
			pt, _, ok := sp.anchor(vec{X: .5 + .88*float32(i%5), Y: .06, Z: .14 + .94*float32(i/5)})
			if !ok {
				previous = math3d.Vec2{}
				continue
			}
			radius := min(float32(16), max(float32(8), height*.011))
			if previous.X != 0 {
				d.SetStrokeColor(core.RGB(0x426472)).SetLineWidth(2).BeginPath().MoveTo(previous.X+radius, previous.Y).LineTo(pt.X-radius, pt.Y).Stroke()
			}
			previous = pt
			bg := core.RGB(0x233652)
			icon := StationIcon(f.Kind, id, level)
			if approved {
				bg = core.RGB(0x117861)
				icon = lucide.CheckCheck
			}
			d.SetFillColor(bg).BeginPath().Ellipse(pt.X, pt.Y, radius, radius).Fill()
			d.SetFillColor(core.RGB(0xffedba)).DrawSVGIn(icon(), pt.X-radius*.6, pt.Y-radius*.6, radius*1.2, radius*1.2)
			w.signs = append(w.signs, signHit{room: id, seat: -1, x0: pt.X - radius, y0: pt.Y - radius, x1: pt.X + radius, y1: pt.Y + radius})
		}
	}
	// Nearer signs draw last so they stay on top (stable insertion sort on <=15 signs).
	for i := 1; i < len(signs); i++ {
		cur := signs[i]
		j := i - 1
		for j >= 0 && signs[j].depth < cur.depth {
			signs[j+1] = signs[j]
			j--
		}
		signs[j+1] = cur
	}
	w.signScratch = signs
	small := overviewMix(w.targetDistance()) >= .5 || f.ControlRoom
	for i := range signs {
		s := &signs[i]
		focused := f.ControlRoom && f.FocusRoom != "" && s.c.room == f.FocusRoom
		left, top, sw, sh := w.drawSignMeta(d, s.pt.X, s.pt.Y, s.c, f.Kind, small, focused, width)
		// A few pixels of slack around the capsule make it easier to hit.
		w.signs = append(w.signs, signHit{room: s.c.room, seat: -1, x0: left - 4, y0: top - 4, x1: left + sw + 4, y1: top + sh + 4})
	}
	if f.Wing != 0 && small && !f.ControlRoom {
		return true
	}
	tags := w.tagScratch[:0]
	hires := f.ActiveHires()
	if f.ControlRoom {
		for idx := range f.Crews {
			c := f.Crews[idx]
			r, ok := floorPlan.room(c.Room)
			if !ok {
				continue
			}
			c.vacate(r.seatsFor(hires))
			names := c.Names
			if c.Room == f.Room && f.Names != ([4]string{}) {
				// Keep live preview names if the current room has them and crew doesn't.
				for n := range 4 {
					if names[n] == "" && f.Names[n] != "" {
						names[n] = f.Names[n]
					}
				}
			}
			buf, n := w.livePeopleBuf(r, c, names)
			for i := range n {
				p := buf[i]
				status := c.resolvedSeatStatus(p.seat)
				sel := (f.SelectedEmployee != "" && c.Employees[p.seat] == f.SelectedEmployee) ||
					(f.FocusRoom == c.Room && f.FocusSeat == p.seat)
				tags = w.addControlTagVP(d, sp, tags, c.Room, p, status, sel)
			}
		}
	} else {
		if r, ok := floorPlan.room(f.Room); ok {
			c, _ := f.crewFor(f.Room)
			buf, n := w.livePeopleBuf(r, c, f.Names)
			for i := range n {
				p := buf[i]
				marked := p.seat == 0 || p.seat == f.Selected || p.seat == f.Active
				tags = w.addTagVP(d, sp, tags, f.Room, p, marked, p.seat == f.Active)
			}
		}
		if id := nearbyRoom(f, w.player, 9); id != "" {
			r, _ := floorPlan.room(id)
			c, _ := f.crewFor(id)
			buf, n := w.livePeopleBuf(r, c, c.Names)
			for i := range n {
				tags = w.addTagVP(d, sp, tags, id, buf[i], false, false)
			}
		}
	}
	calls := w.callScratch[:0]
	for idx := range f.Crews {
		c := &f.Crews[idx]
		if !c.NeedsYou {
			continue
		}
		r, ok := floorPlan.room(c.Room)
		if !ok || r.Call == nil {
			continue
		}
		names := c.Names
		if c.Room == f.Room {
			names = f.Names
		}
		if names[0] == "" {
			continue
		}
		// Present and Call are [x, z, yaw].
		at := r.at([2]float32{r.Call[0], r.Call[1]})
		if c.Reporting {
			at = reportPoint
		}
		head := at.Add(vec{Y: tagHeight(true) + .55})
		if spSpot, ok := w.crewSpot(c.Room, 0); ok {
			// The bubble goes up with the lead's raised hand, once they reach the door.
			if !spSpot.Calling {
				continue
			}
			head = spSpot.Pos.Add(vec{Y: tagHeight(spSpot.Standing) + .55})
		}
		if pt, _, ok := sp.anchor(head); ok {
			calls = append(calls, callEntry{c.Room, pt})
		}
	}
	w.callScratch = calls
	// A calling lead's bubble replaces their diamond and sits on top of their name tag, so the two never cover each other.
	for _, cl := range calls {
		for i := range tags {
			if tags[i].room == cl.room && tags[i].p.seat == 0 {
				tags[i].bubble = true
			}
		}
	}
	w.spreadTagsBuf(tags)
	w.tagScratch = tags
	for _, t := range tags {
		w.drawTag(d, t)
		if t.compact {
			w.signs = append(w.signs, signHit{room: t.room, seat: t.p.seat, x0: t.x - t.w/2 - 3, y0: t.y - 17, x1: t.x + t.w/2 + 3, y1: t.y + 7})
		}
	}
	for _, cl := range calls {
		anchor := cl.pt
		placed := false
		for _, t := range tags {
			if t.bubble && t.room == cl.room {
				anchor = math3d.Vec2{X: t.x, Y: t.y - 46}
				w.drawBubble(d, t.x, t.y-46)
				placed = true
			}
		}
		if !placed {
			w.drawBubble(d, cl.pt.X, cl.pt.Y)
		}
		w.signs = append(w.signs, signHit{room: cl.room, seat: -1, x0: anchor.X - 18, y0: anchor.Y - 18, x1: anchor.X + 18, y1: anchor.Y + 18})
	}
	return true
}

// drawSign draws a room's capsule sign with its bottom centre at (x, y): status dot, icon, room name and headcount. It returns the capsule's left, top, width and height.
func (w *world) drawSign(d *core.Drawing, x, y float32, c Crew, kind string, small, focused bool, viewport float32) (float32, float32, float32, float32) {
	return w.drawSignMeta(d, x, y, signMeta{room: c.Room, title: c.Title, headcount: c.Headcount(), needsYou: c.NeedsYou, dot: c.Dot()}, kind, small, focused, viewport)
}

func (w *world) drawSignMeta(d *core.Drawing, x, y float32, c signMeta, kind string, small, focused bool, viewport float32) (float32, float32, float32, float32) {
	size, iconSize, h := float32(13), float32(14), float32(26)
	if small {
		size, iconSize, h = 11, 12, 22
	}
	font := core.Font{Size: core.Points(size), Weight: core.FontWeightSemibold}
	headcount := c.headcount
	count := ""
	if c.needsYou {
		count = "!"
	} else if headcount > 0 && c.room != "lobby" {
		count = headcountLabels[headcount]
	}
	countFont := core.Font{Size: core.Points(size - 1), Weight: core.FontWeightMedium}
	tw := float32(d.TextMetrics(c.title, font).Width)
	cw := float32(0)
	if count != "" {
		cw = float32(d.TextMetrics(count, countFont).Width)
	}
	pad, dot := h*.42, h*.17
	width := pad + 2*dot + 7 + iconSize + 6 + tw + 9 + cw + pad
	if count == "" {
		width -= 9 + cw
	}
	left, top := max(5, min(viewport-width-5, x-width/2)), y-h-6
	alpha := float32(.9)
	text := core.RGB(0xffffff)
	if headcount == 0 && c.room != "@board" && c.room != "@ceo" && c.room != "@lift" && !c.needsYou {
		alpha, text = .7, core.RGB(0xb9c2d6)
	}
	d.SetFillColor(core.RGBA(0x142543, alpha)).BeginPath().RoundRect(left, top, width, h, h/2).Fill()
	border := core.RGBA(0xffffff, .14)
	borderW := float32(1)
	if focused {
		border = core.RGB(0x5ef2d6)
		borderW = 1.8
	}
	d.SetStrokeColor(border).SetLineWidth(borderW).BeginPath().RoundRect(left+.5, top+.5, width-1, h-1, h/2).Stroke()
	cx, cy := left+pad+dot, top+h/2
	if c.needsYou {
		pulse := .5 + .5*sin(w.elapsed*5)
		d.SetFillColor(core.RGBA(0xffb648, .4*(1-pulse))).BeginPath().Ellipse(cx, cy, dot+5*pulse, dot+5*pulse).Fill()
	}
	d.SetFillColor(c.dot).BeginPath().Ellipse(cx, cy, dot, dot).Fill()
	ix := cx + dot + 7
	if icon := StationIcon(kind, c.room, w.level); icon != nil {
		d.SetFillColor(core.RGB(0xffdc89)).DrawSVGIn(icon(), ix, cy-iconSize/2, iconSize, iconSize)
	}
	tx := ix + iconSize + 6
	d.SetFillColor(text).FillText(c.title, tx, cy+size*.36, font)
	if count != "" {
		color := core.RGBA(0xffffff, .75)
		if c.needsYou {
			color = c.dot
		} else {
			d.SetFillColor(color).DrawSVGIn(lucide.Users(), tx+tw+4, cy-5, 10, 10)
		}
		d.SetFillColor(color).FillText(count, tx+tw+9, cy+size*.34, countFont)
	}
	return left, top, width, h
}

// tag is a person's name capsule laid out on screen: (x, y) is the text baseline centre and w the capsule width.
type tag struct {
	room           string
	p              person
	name           string
	x, y, w        float32
	marked, active bool
	bubble         bool
	compact        bool
	selected       bool
	status         string
}

const tagH = 26

var controlTagFont = core.Font{Size: 11, Weight: core.FontWeightSemibold}

// addTagVP projects a person's name tag using a precomputed ViewProj matrix.
func (w *world) addTagVP(d *core.Drawing, sp screenProjector, tags []tag, room string, p person, marked, active bool) []tag {
	pt, _, ok := sp.anchor(p.pos.Add(vec{Y: tagHeight(p.standing)}))
	if !ok {
		return tags
	}
	name := w.truncateCached(p.name, 12)
	tw := float32(d.TextMetrics(name, tagFont).Width)
	return append(tags, tag{room: room, p: p, name: name, x: pt.X, y: pt.Y, w: tw + 26, marked: marked, active: active})
}

// addControlTagVP projects a compact live status pill for an employee in Central Control Room mode.
func (w *world) addControlTagVP(d *core.Drawing, sp screenProjector, tags []tag, room string, p person, status string, selected bool) []tag {
	pt, _, ok := sp.anchor(p.pos.Add(vec{Y: tagHeight(p.standing)}))
	if !ok {
		return tags
	}
	name := w.truncateCached(p.name, 10)
	tw := float32(d.TextMetrics(name, controlTagFont).Width)
	return append(tags, tag{
		room:     room,
		p:        p,
		name:     name,
		x:        pt.X,
		y:        pt.Y,
		w:        tw + 26,
		compact:  true,
		selected: selected,
		status:   status,
		marked:   status == SeatAttention || status == SeatError,
	})
}

var tagFont = core.Font{Size: 14, Weight: core.FontWeightSemibold}

// spreadTags lifts overlapping name tags apart. Seated neighbours and a sofa pair project to nearly the same spot, so the tag higher on screen (further from the camera) moves up until the capsules clear by a few pixels, with the room for a bubble or diamond above it counted in.
func spreadTags(tags []tag) {
	spreadTagsWith(tags, make([]int, len(tags)))
}

func (w *world) spreadTagsBuf(tags []tag) {
	if cap(w.orderScratch) < len(tags) {
		w.orderScratch = make([]int, len(tags))
	} else {
		w.orderScratch = w.orderScratch[:len(tags)]
	}
	spreadTagsWith(tags, w.orderScratch)
}

func spreadTagsWith(tags []tag, order []int) {
	const gap = 4
	for i := range order {
		order[i] = i
	}
	// Bottom-most first: nearer tags keep their place and push the ones behind them upward.
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(tags[b].y, tags[a].y) })
	for k, i := range order {
		a := &tags[i]
		for pass := 0; pass < len(order); pass++ {
			moved := false
			for _, j := range order[:k] {
				b := &tags[j]
				if absf(a.x-b.x) >= (a.w+b.w)/2+gap {
					continue
				}
				top := b.y - tagH - gap
				if b.bubble || b.marked {
					top -= 30
				}
				if a.y > top {
					a.y = top
					moved = true
				}
			}
			if !moved {
				break
			}
		}
	}
}

// drawTag draws a person's name capsule, with the bobbing diamond over the lead, the selected seat and the active worker; a calling lead shows the bubble instead of the diamond.
func (w *world) drawTag(d *core.Drawing, t tag) {
	x, y := t.x, t.y
	if t.compact {
		const h = float32(20)
		left, top := x-t.w/2, y-15
		bg := core.RGBA(0x0c1b33, .90)
		if t.selected {
			bg = core.RGBA(0x143154, .96)
		}
		d.SetFillColor(bg).BeginPath().RoundRect(left, top, t.w, h, h/2).Fill()
		border := core.RGBA(0xffffff, .16)
		bw := float32(1)
		if t.selected {
			border = core.RGB(0x5ef2d6)
			bw = 1.8
		} else if t.status == SeatError {
			border = core.RGBA(0xff6b60, .75)
		} else if t.status == SeatAttention {
			border = core.RGBA(0xffb648, .75)
		}
		d.SetStrokeColor(border).SetLineWidth(bw).BeginPath().RoundRect(left+.5, top+.5, t.w-1, h-1, h/2).Stroke()
		dot := SeatStatusColor(t.status)
		dx, dy := left+10, top+h/2
		if t.status == SeatWorking || t.status == SeatAttention || t.status == SeatError || t.status == SeatCelebrating {
			pulse := .5 + .5*sin(w.elapsed*5.5)
			d.SetFillColor(ui.Alpha(dot, .38*(1-pulse))).BeginPath().Ellipse(dx, dy, 3.5+4*pulse, 3.5+4*pulse).Fill()
		}
		d.SetFillColor(dot).BeginPath().Ellipse(dx, dy, 3.5, 3.5).Fill()
		d.SetFillColor(core.RGB(0xffffff)).FillText(t.name, left+18, top+13.8, controlTagFont)
		if (t.status == SeatError || t.status == SeatAttention) && !t.bubble {
			beaconColor := core.RGB(0xffb648)
			if t.status == SeatError {
				beaconColor = core.RGB(0xff5f57)
			}
			by := top - 11 + 2.5*sin(w.elapsed*5)
			d.SetFillColor(beaconColor).BeginPath().Ellipse(x, by, 8.5, 8.5).Fill()
			bFont := core.Font{Size: 12, Weight: core.FontWeightBold}
			btw := float32(d.TextMetrics("!", bFont).Width)
			d.SetFillColor(core.RGB(0x1b0f05)).FillText("!", x-btw/2, by+4.2, bFont)
		}
		return
	}
	d.SetFillColor(core.RGBA(0x142543, .86)).BeginPath().RoundRect(x-t.w/2, y-19, t.w, tagH, 13).Fill()
	d.SetFillColor(core.RGB(0xffffff)).FillText(t.name, x-(t.w-26)/2, y, tagFont)
	if !t.marked || t.bubble {
		return
	}
	c := core.RGB(0xffda72)
	if t.active {
		c = core.RGB(0x46ffcd)
	}
	d.Save().Translate(x, y-37+4*sin(w.elapsed*3)).Rotate(.785)
	d.SetFillColor(c).BeginPath().Rect(-9, -9, 18, 18).Fill()
	d.SetFillColor(core.RGB(0x364369)).BeginPath().Rect(-5, -5, 10, 10).Fill().Restore()
}

// beamPoint resolves a room or seat reference to a 3D world anchor for CommandBeams.
func (w *world) beamPoint(f Floor, room string, seat int) (vec, bool) {
	if room == "" || room == "@ceo" {
		return vec{X: -2.86, Y: 1.15, Z: .16}, true
	}
	r, ok := f.storey().room(room)
	if !ok {
		return vec{}, false
	}
	if seat >= 0 && seat < len(r.Seats) {
		if sp, has := w.crewSpot(r.ID, seat); has {
			return sp.Pos.Add(vec{Y: 1.15}), true
		}
		return r.at(r.Seats[seat].Pos).Add(vec{Y: 1.15}), true
	}
	return vec{X: r.Center[0], Y: 1.15, Z: r.Center[1]}, true
}

func beamColor(kind string) core.Color {
	switch kind {
	case "reassign":
		return core.RGB(0xb995ff)
	case "broadcast":
		return core.RGB(0xffcf5c)
	case "approve":
		return core.RGB(0x4ee89d)
	default:
		return core.RGB(0x46f0d2)
	}
}

// drawCommandBeams renders animated 3D dispatch arcs with travelling pulses and target floor ripples.
func (w *world) drawCommandBeams(d *core.Drawing, sp screenProjector, f Floor) {
	const segs = 18
	for _, ab := range w.beams {
		dur := ab.beam.Duration
		if dur <= 0 {
			dur = 3.0
		}
		age := w.elapsed - ab.start
		if age < 0 || age >= dur {
			continue
		}
		from, okFrom := w.beamPoint(f, ab.beam.FromRoom, -1)
		to, okTo := w.beamPoint(f, ab.beam.ToRoom, ab.beam.ToSeat)
		if !okFrom || !okTo {
			continue
		}
		u := age / dur
		fade := smooth(min(1, u*6)) * smooth(min(1, (1-u)*2.4))
		col := beamColor(ab.beam.Kind)
		lift := float32(1.4) + min(3.2, from.Sub(to).Len()*.18)
		arcAt := func(s float32) vec {
			p := from.Add(to.Sub(from).Scale(s))
			p.Y += 4 * s * (1 - s) * lift
			return p
		}
		var pts [segs + 1]math3d.Vec2
		allVisible := true
		for i := 0; i <= segs; i++ {
			pt, _, ok := sp.project(arcAt(float32(i) / segs))
			if !ok {
				allVisible = false
				break
			}
			pts[i] = pt
		}
		if allVisible {
			// Soft glow pass
			d.SetStrokeColor(ui.Alpha(col, .24*fade)).SetLineWidth(6).BeginPath().MoveTo(pts[0].X, pts[0].Y)
			for i := 1; i <= segs; i++ {
				d.LineTo(pts[i].X, pts[i].Y)
			}
			d.Stroke()
			// Core arc pass
			d.SetStrokeColor(ui.Alpha(col, .86*fade)).SetLineWidth(2.2).BeginPath().MoveTo(pts[0].X, pts[0].Y)
			for i := 1; i <= segs; i++ {
				d.LineTo(pts[i].X, pts[i].Y)
			}
			d.Stroke()
		}
		// Travelling pulses along the arc
		for _, offset := range [2]float32{0, .48} {
			travel := float32(math.Mod(float64(u*2.2+offset), 1.0))
			if pt, _, ok := sp.project(arcAt(travel)); ok {
				d.SetFillColor(ui.Alpha(col, .36*fade)).BeginPath().Ellipse(pt.X, pt.Y, 9, 9).Fill()
				d.SetFillColor(core.RGBA(0xffffff, .95*fade)).BeginPath().Ellipse(pt.X, pt.Y, 3.6, 3.6).Fill()
			}
		}
		// Expanding landing ripple on the floor
		ripple := float32(math.Mod(float64(u*2.0), 1.0))
		floorAt := vec{X: to.X, Y: .08, Z: to.Z}
		w.drawFloorRing(d, sp, floorAt, .45+1.1*ripple, ui.Alpha(col, .72*fade*(1-ripple)), 2.0)
	}
}

// drawControlReticle draws a pulsing perspective ring around the selected employee or room in Control Room mode.
func (w *world) drawControlReticle(d *core.Drawing, sp screenProjector, f Floor) {
	var target vec
	var radius float32
	found := false
	if f.SelectedEmployee != "" && f.Crews != nil {
		for _, c := range f.Crews {
			r, ok := f.storey().room(c.Room)
			if !ok {
				continue
			}
			for seat, empID := range c.Employees {
				if empID == f.SelectedEmployee {
					if cs, has := w.crewSpot(c.Room, seat); has {
						target = vec{X: cs.Pos.X, Y: .08, Z: cs.Pos.Z}
					} else {
						p := r.at(r.Seats[seat].Pos)
						target = vec{X: p.X, Y: .08, Z: p.Z}
					}
					radius = .84
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	}
	if !found && f.FocusRoom != "" {
		if r, ok := f.storey().room(f.FocusRoom); ok {
			if f.FocusSeat >= 0 && f.FocusSeat < len(r.Seats) {
				if cs, has := w.crewSpot(r.ID, f.FocusSeat); has {
					target = vec{X: cs.Pos.X, Y: .08, Z: cs.Pos.Z}
				} else {
					p := r.at(r.Seats[f.FocusSeat].Pos)
					target = vec{X: p.X, Y: .08, Z: p.Z}
				}
				radius = .84
			} else {
				target = vec{X: r.Center[0], Y: .08, Z: r.Center[1]}
				radius = 1.85
			}
			found = true
		}
	}
	if !found {
		return
	}
	pulse := .5 + .5*sin(w.elapsed*4.2)
	w.drawFloorRing(d, sp, target, radius+.07*pulse, core.RGBA(0x5ef2d6, .92), 2.4)
	w.drawFloorRing(d, sp, target, radius+.22+.18*pulse, core.RGBA(0x5ef2d6, .35*(1-pulse)), 1.6)
}

var floorRingSinCos = func() (pts [24][2]float32) {
	for i := range pts {
		a := float64(i) * 2 * math.Pi / 24
		s, c := math.Sincos(a)
		pts[i] = [2]float32{float32(s), float32(c)}
	}
	return pts
}()

func (w *world) drawFloorRing(d *core.Drawing, sp screenProjector, center vec, radius float32, col core.Color, strokeW float32) {
	var first math3d.Vec2
	started := false
	d.SetStrokeColor(col).SetLineWidth(strokeW).BeginPath()
	for _, sc := range floorRingSinCos {
		p := vec{X: center.X + sc[1]*radius, Y: center.Y, Z: center.Z + sc[0]*radius}
		pt, _, ok := sp.project(p)
		if !ok {
			return
		}
		if !started {
			first = pt
			d.MoveTo(pt.X, pt.Y)
			started = true
		} else {
			d.LineTo(pt.X, pt.Y)
		}
	}
	if started {
		d.LineTo(first.X, first.Y).Stroke()
	}
}

// drawBubble draws the "!" a lead raises while the room waits for the CEO.
func (w *world) drawBubble(d *core.Drawing, x, y float32) {
	y += 3 * sin(w.elapsed*4)
	font := core.Font{Size: 17, Weight: core.FontWeightBold}
	d.SetFillColor(core.RGB(0xffb648)).BeginPath().Ellipse(x, y, 14, 14).Fill()
	d.BeginPath().MoveTo(x-5, y+11).LineTo(x, y+21).LineTo(x+5, y+11).ClosePath().Fill()
	tw := float32(d.TextMetrics("!", font).Width)
	d.SetFillColor(core.RGB(0x2a1a05)).FillText("!", x-tw/2, y+6, font)
}

// chartFaces picks the software chart's portraits for a room: the same models the 3D floor seats there (crewModels), whose names match the portrait artwork.
func chartFaces(c Crew, names [4]string) [4]string {
	c.Names = names
	return crewModels(c)
}

// officeChart draws the office floor plan on the software adapter. It reports whether it drew it.
func (w *world) officeChart(d *core.Drawing, cam *scene3d.Camera, width, height float32, f Floor) bool {
	return w.officeChartWith(d, newScreenProjector(cam, width, height), f)
}

func (w *world) officeChartWith(d *core.Drawing, sp screenProjector, f Floor) bool {
	layout := f.storey()
	if !f.Office || f.Crews == nil {
		return false
	}
	width, height := sp.width, sp.height
	vp := &sp.vp
	halfW, halfH := sp.halfW, sp.halfH
	projectXZ := func(x, z float32) math3d.Vec2 {
		cw := vp[3]*x + vp[11]*z + vp[15]
		if cw <= 1e-6 {
			return math3d.Vec2{}
		}
		invW := 1 / cw
		cx := (vp[0]*x + vp[8]*z + vp[12]) * invW
		cy := (vp[1]*x + vp[9]*z + vp[13]) * invW
		return math3d.Vec2{X: (cx + 1) * halfW, Y: (1 - cy) * halfH}
	}
	addQuad := func(x0, z0, x1, z1 float32) {
		a, b, c, e := projectXZ(x0, z0), projectXZ(x1, z0), projectXZ(x1, z1), projectXZ(x0, z1)
		d.MoveTo(a.X, a.Y).LineTo(b.X, b.Y).LineTo(c.X, c.Y).LineTo(e.X, e.Y).ClosePath()
	}
	quad := func(x0, z0, x1, z1 float32) {
		d.BeginPath()
		addQuad(x0, z0, x1, z1)
		d.Fill()
	}
	addLine := func(x0, z0, x1, z1 float32) {
		a, b := projectXZ(x0, z0), projectXZ(x1, z1)
		d.MoveTo(a.X, a.Y).LineTo(b.X, b.Y)
	}
	d.SetFillColor(core.RGB(0x1a2236)).BeginPath().Rect(0, 0, width, height).Fill()
	base := uint32(0x2b3550)
	if f.Upper {
		base = 0x264654
	}
	if f.Evening {
		base = 0x271f3c
	}
	d.SetFillColor(core.RGB(base)).BeginPath()
	addQuad(layout.Terrace.Min[0], layout.Terrace.Min[1], layout.Terrace.Max[0], layout.Terrace.Max[1])
	addQuad(layout.Bounds.Min[0]-.3, layout.Bounds.Min[1]-.3, layout.Bounds.Max[0]+.3, layout.Bounds.Max[1]+.3)
	d.Fill()
	d.SetStrokeColor(core.RGBA(0xffeac5, .16)).SetLineWidth(2).BeginPath()
	for _, e := range layout.Graph.Edges {
		a, b := layout.Graph.Nodes[e[0]], layout.Graph.Nodes[e[1]]
		addLine(a[0], a[1], b[0], b[1])
	}
	d.Stroke()
	// The executive suite, project wall and service wings share the 3D collision plan.
	if len(layout.Props) > 0 {
		d.SetFillColor(core.RGB(0x45657a)).BeginPath()
		for _, prop := range layout.Props {
			addQuad(prop.Min[0], prop.Min[1], prop.Max[0], prop.Max[1])
		}
		d.Fill()
	}
	d.SetFillColor(core.RGB(0x5a6684))
	quad(layout.Core.Min[0], layout.Core.Min[1], layout.Core.Max[0], layout.Core.Max[1])
	var roomCrews [16]Crew
	var roomLit [16]bool
	nRooms := len(layout.Rooms)
	hires := f.ActiveHires()
	for idx := range f.Crews {
		c := f.Crews[idx]
		ri, ok := layout.roomIndex[c.Room]
		if !ok || ri >= nRooms {
			continue
		}
		c.vacate(layout.Rooms[ri].seatsFor(hires))
		roomCrews[ri] = c
		roomLit[ri] = c.Headcount() > 0
	}
	// Batch room fills by lit/unlit state (2 paths instead of 12).
	started := false
	for i := range nRooms {
		if roomLit[i] {
			continue
		}
		if !started {
			d.SetFillColor(core.RGB(0x232c42)).BeginPath()
			started = true
		}
		r := &layout.Rooms[i]
		addQuad(r.Center[0]-r.Half[0], r.Center[1]-r.Half[1], r.Center[0]+r.Half[0], r.Center[1]+r.Half[1])
	}
	if started {
		d.Fill()
	}
	started = false
	for i := range nRooms {
		if !roomLit[i] {
			continue
		}
		if !started {
			d.SetFillColor(core.RGB(0x3d4c6e)).BeginPath()
			started = true
		}
		r := &layout.Rooms[i]
		addQuad(r.Center[0]-r.Half[0], r.Center[1]-r.Half[1], r.Center[0]+r.Half[0], r.Center[1]+r.Half[1])
	}
	if started {
		d.Fill()
	}
	if w.closeup < .76 {
		// Batch all room obstacles into a single path.
		started = false
		for i := range nRooms {
			r := &layout.Rooms[i]
			for _, b := range r.Obstacles {
				if b.Min[0] < -r.Half[0] || b.Max[0] > r.Half[0] || b.Min[1] < -r.Half[1] || b.Max[1] > r.Half[1] {
					continue
				}
				if !started {
					d.SetFillColor(core.RGB(0x495d78)).BeginPath()
					started = true
				}
				area := r.worldRect(b)
				addQuad(area.Min[0], area.Min[1], area.Max[0], area.Max[1])
			}
		}
		if started {
			d.Fill()
		}
		// Batch all desk components across all rooms by color (5 paths instead of 4 * totalSeats).
		// Precompute sin/cos once per desk seat instead of calling frame.turn (sin+cos) 12 times per seat.
		type deskSeatFrame struct {
			ox, oz float32
			s, c   float32
			lit    bool
		}
		deskAt := func(df *deskSeatFrame, lx, lz float32) (float32, float32) {
			return df.ox + lx*df.c + lz*df.s, df.oz + lz*df.c - lx*df.s
		}
		var deskSeats [48]deskSeatFrame
		nDesks := 0
		for i := range nRooms {
			r := &layout.Rooms[i]
			if r.Kind != "desk" || island(*r) {
				continue
			}
			lit := roomLit[i]
			for _, s := range r.Seats[:r.furnished()] {
				orig := r.at(s.Pos)
				sy, cy := math.Sincos(float64(s.Yaw))
				deskSeats[nDesks] = deskSeatFrame{ox: orig.X, oz: orig.Z, s: float32(sy), c: float32(cy), lit: lit}
				nDesks++
			}
		}
		if nDesks > 0 {
			d.SetFillColor(core.RGB(0x162335)).BeginPath()
			for i := range nDesks {
				df := &deskSeats[i]
				ax, az := deskAt(df, -.29, -.29)
				bx, bz := deskAt(df, .29, .23)
				addQuad(ax, az, bx, bz)
			}
			d.Fill()
			d.SetFillColor(core.RGB(0x59708b)).BeginPath()
			for i := range nDesks {
				df := &deskSeats[i]
				ax, az := deskAt(df, -.24, -.22)
				bx, bz := deskAt(df, .24, .17)
				addQuad(ax, az, bx, bz)
			}
			d.Fill()
			started = false
			for i := range nDesks {
				if !deskSeats[i].lit {
					continue
				}
				if !started {
					d.SetFillColor(core.RGB(0xe4c795)).BeginPath()
					started = true
				}
				df := &deskSeats[i]
				ax, az := deskAt(df, -.63, .30)
				bx, bz := deskAt(df, .63, 1.0)
				addQuad(ax, az, bx, bz)
			}
			if started {
				d.Fill()
			}
			started = false
			for i := range nDesks {
				if deskSeats[i].lit {
					continue
				}
				if !started {
					d.SetFillColor(core.RGB(0x92a4b2)).BeginPath()
					started = true
				}
				df := &deskSeats[i]
				ax, az := deskAt(df, -.63, .30)
				bx, bz := deskAt(df, .63, 1.0)
				addQuad(ax, az, bx, bz)
			}
			if started {
				d.Fill()
			}
			d.SetFillColor(core.RGB(0x1b2b40)).BeginPath()
			for i := range nDesks {
				df := &deskSeats[i]
				ax, az := deskAt(df, -.44, .69)
				bx, bz := deskAt(df, .44, .85)
				addQuad(ax, az, bx, bz)
				ax, az = deskAt(df, -.22, .37)
				bx, bz = deskAt(df, .22, .48)
				addQuad(ax, az, bx, bz)
			}
			d.Fill()
		}
	}
	// Batch non-active room walls into one stroke pass, then draw active room wall on top.
	addRoomWalls := func(r *roomLayout) {
		x0, z0, x1, z1 := r.Center[0]-r.Half[0], r.Center[1]-r.Half[1], r.Center[0]+r.Half[0], r.Center[1]+r.Half[1]
		addLine(x0, z0, x1, z0)
		if r.Closed {
			addLine(x0, z0, x0, z1)
			addLine(x1, z0, x1, z1)
			// The front wall is open across the door.
			addLine(x0, z1, r.Center[0]+r.Door[0], z1)
			addLine(r.Center[0]+r.Door[1], z1, x1, z1)
		}
	}
	activeIdx := -1
	started = false
	for i := range nRooms {
		r := &layout.Rooms[i]
		if r.ID == f.Room {
			activeIdx = i
			continue
		}
		if !started {
			d.SetStrokeColor(core.RGBA(0xdfe6f5, .55)).SetLineWidth(3).BeginPath()
			started = true
		}
		addRoomWalls(r)
	}
	if started {
		d.Stroke()
	}
	if activeIdx >= 0 {
		d.SetStrokeColor(motion.Gilt()).SetLineWidth(3).BeginPath()
		addRoomWalls(&layout.Rooms[activeIdx])
		d.Stroke()
	}
	if w.closeup <= .76 {
		pt, _, _ := sp.project(w.player.Add(vec{Y: .74 + w.height}))
		w.chartPortrait(d, "ceo", pt.X, pt.Y, 20)
	}
	for i := range nRooms {
		r := &layout.Rooms[i]
		c := roomCrews[i]
		names, current := c.Names, r.ID == f.Room
		if current {
			names = f.Names
		}
		faces := chartFaces(c, names)
		buf, n := roomPeopleBuf(r, c, names)
		for pi := range n {
			p := buf[pi]
			focus := current && p.seat == w.focus
			if w.closeup > .76 && !focus {
				continue
			}
			head := p.pos.Add(vec{Y: tagHeight(p.standing) - .6})
			pt, _, ok := sp.anchor(head)
			if !ok {
				continue
			}
			edge, _, _ := sp.project(head.Add(vec{X: .34}))
			radius := max(7, min(28, edge.X-pt.X))
			if focus {
				radius += (min(width, height)*.24 - radius) * w.closeup
			}
			w.chartPortrait(d, faces[p.seat], pt.X, pt.Y, radius)
		}
	}
	return true
}

// chartPortrait draws a round gilt-framed portrait centred on (x, y).
func (w *world) chartPortrait(d *core.Drawing, id string, x, y, r float32) {
	d.Save().Translate(x, y)
	d.SetFillColor(motion.Gilt()).BeginPath().RoundRect(-r-2, -r-2, 2*r+4, 2*r+4, r+2).Fill()
	d.BeginPath().RoundRect(-r, -r, 2*r, 2*r, r).Clip()
	d.DrawImageIn(motion.Artwork(id), -r, -r, 2*r, 2*r).Restore()
}

const MinimapWidth = 252
const MinimapHeight = 176

func mapPoint(l *officeLayout, x, z float32) (float32, float32) {
	b := l.Bounds
	return 22 + (x-b.Min[0])*(MinimapWidth-44)/(b.Max[0]-b.Min[0]), 48 + (z-b.Min[1])*(MinimapHeight-68)/(b.Max[1]-b.Min[1])
}

// Map buttons and the player marker share the same floor projection.
func (w *world) drawMinimap(d *core.Drawing, f Floor) {
	l := f.storey()
	box := func(x, y, width, height, r float32, c core.Color) {
		d.SetFillColor(c).BeginPath().RoundRect(x, y, width, height, r).Fill()
	}
	box(8, 35, MinimapWidth-16, MinimapHeight-43, 10, core.RGB(0x192f49))
	d.SetStrokeColor(core.RGB(0x385574)).SetLineWidth(2).BeginPath()
	for _, edge := range l.Graph.Edges {
		a, b := l.Graph.Nodes[edge[0]], l.Graph.Nodes[edge[1]]
		x1, y1 := mapPoint(l, a[0], a[1])
		x2, y2 := mapPoint(l, b[0], b[1])
		d.MoveTo(x1, y1).LineTo(x2, y2)
	}
	d.Stroke()
	cx, cy := mapPoint(l, l.Core.Min[0], l.Core.Min[1])
	box(cx, cy, 12, 7, 2, core.RGB(0x8fa6c6))
	for _, r := range l.Rooms {
		x, y := mapPoint(l, r.Center[0], r.Center[1])
		bg, fg := core.RGB(0x34526e), core.RGB(0xe0edff)
		if r.ID == f.Room {
			bg, fg = core.RGB(0xffda88), core.RGB(0x142843)
		}
		box(x-14, y-11, 28, 22, 6, bg)
		if icon := StationIcon(f.Kind, r.ID, f.Level); icon != nil {
			d.SetFillColor(fg).DrawSVGIn(icon(), x-7, y-7, 14, 14)
		}
		if c, ok := f.crewFor(r.ID); ok && c.Headcount() > 0 {
			dot := core.RGB(0x69ead1)
			if c.NeedsYou {
				dot = core.RGB(0xff826a)
			}
			box(x+9, y-12, 6, 6, 3, dot)
		}
	}
	x, y := mapPoint(l, w.player.X, w.player.Z)
	x, y = max(18, min(MinimapWidth-18, x)), max(44, min(MinimapHeight-18, y))
	box(x-9, y-9, 18, 18, 9, core.RGBA(0x55ffeb, .32))
	dx, dz := sin(w.yaw), cos(w.yaw)
	d.SetFillColor(core.RGB(0xffffff)).BeginPath().MoveTo(x+11*dx, y+11*dz).LineTo(x-4*dz, y+4*dx).LineTo(x+4*dz, y-4*dx).Fill()
	box(x-5, y-5, 10, 10, 5, core.RGB(0xffffff))
	box(x-3, y-3, 6, 6, 3, core.RGB(0x00b7a6))
}
