package screens

import (
	"cmp"
	"fmt"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"math"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type floorDesks struct{ occupied, capacity int }

// wallOccupancy counts the desks of the company's active floors and who sits at them. A room offers its lead's seat and the company's specialist desks, as far as the scene has chairs for them.
func wallOccupancy(staff []protocol.StudioEmployee, p protocol.StudioProfile) [protocol.StudioFloors]floorDesks {
	var desks [protocol.StudioFloors]floorDesks
	floors := max(1, min(p.Floors, protocol.StudioFloors))
	capacity := func(level int, room string) int { return studio.DeskCapacity(level, room, p.Hires) }
	for level := range floors {
		for _, r := range rooms {
			desks[level].capacity += capacity(level, r.id)
		}
	}
	type place struct {
		level, seat int
		room        string
	}
	used := map[place]bool{}
	for _, p := range staff {
		key := place{p.Level, p.Seat, p.Room}
		if p.OffDuty || p.Level < 0 || p.Level >= floors || p.Seat < 0 || p.Seat >= 4 || capacity(p.Level, p.Room) == 0 || used[key] {
			continue
		}
		used[key] = true
		// Occupied guest chairs are also made visible by the 3D scene.
		if p.Seat >= capacity(p.Level, p.Room) {
			desks[p.Level].capacity++
		}
		desks[p.Level].occupied++
	}
	return desks
}

type studioAccounts struct {
	turns, unpriced, revisions, accepted, timed int
	usd                                         float64
	elapsed                                     time.Duration
}

func (a *studioAccounts) record(it protocol.BotItem) {
	a.recordPtr(&it)
}

func (a *studioAccounts) recordPtr(it *protocol.BotItem) {
	m := it.Studio
	if m == nil {
		return
	}
	for i := range m.Charges {
		c := &m.Charges[i]
		a.turns++
		a.usd += c.USD
		if c.USD == 0 {
			a.unpriced++
		}
	}
	if m.Phase == "returned" {
		a.revisions++
	}
	if m.Phase == "review" && it.Status == protocol.BotItemClosed {
		a.accepted++
		if m.StartedAt != nil && !it.UpdatedAt.Before(*m.StartedAt) {
			a.timed++
			a.elapsed += it.UpdatedAt.Sub(*m.StartedAt)
		}
	}
}
func (a studioAccounts) summary(cx *core.Scope) string {
	avg := "—"
	if a.timed > 0 {
		avg = (a.elapsed / time.Duration(a.timed)).Round(time.Second).String()
	}
	return fmt.Sprintf("%s  $%.3f    /    %s  %d    /    %s  %d    /    %s  %d    /    %s  %s", locales.StudioSpendReview(cx), a.usd, locales.StudioUnknownCost(cx), a.unpriced, locales.StudioAccepted(cx), a.accepted, locales.StudioRevisions(cx), a.revisions, locales.StudioCycleTime(cx), avg)
}

type wallStats struct {
	accounts studioAccounts
	desks    [protocol.StudioFloors]floorDesks
	// floors and kind come from the company profile: only floors below floors are shown, under the names of kind.
	floors        int
	kind          string
	level         int
	project, room string
	activity      [2]string
	projects      []protocol.Project
	staffList     []protocol.StudioEmployee
	all           []protocol.BotItem
	officeSummary
	floor  [protocol.StudioFloors][5]int // Indexed by officePriority, including queued work.
	week   [7]int
	recent []protocol.BotItem
	levels [8]int
}

type wallOrderKey struct {
	idx    int
	upSec  int64
	upNsec int32
	crSec  int64
	crNsec int32
}

var wallOrderPool = sync.Pool{
	New: func() any {
		s := make([]wallOrderKey, 0, 256)
		return &s
	},
}

func wallSnapshot(items []protocol.BotItem, prefs officeFloors, p protocol.StudioProfile, total officeSummary, now time.Time) wallStats {
	recent := make([]protocol.BotItem, 0, len(items))
	for i := range items {
		if items[i].Studio != nil {
			recent = append(recent, items[i])
		}
	}
	s := wallStats{officeSummary: total, recent: recent, floors: max(1, min(p.Floors, protocol.StudioFloors)), kind: p.Kind}
	loc := now.Location()
	var weekDays [7][2]int
	for i := range weekDays {
		d := now.AddDate(0, 0, i-6)
		weekDays[i] = [2]int{d.Year(), d.YearDay()}
	}
	var replaced map[string]bool
	for i := range recent {
		it := &recent[i]
		s.accounts.recordPtr(it)
		if it.Studio.Previous != "" && it.Studio.QueuedAt == nil {
			if replaced == nil {
				replaced = make(map[string]bool, 8)
			}
			replaced[it.Studio.Previous] = true
		}
		if it.Status == protocol.BotItemClosed && it.Studio.Phase == "review" {
			at := it.UpdatedAt.In(loc)
			y, yd := at.Year(), at.YearDay()
			for wi, wd := range weekDays {
				if wd[0] == y && wd[1] == yd {
					s.week[wi]++
					break
				}
			}
		}
	}
	for i := range recent {
		it := &recent[i]
		if prio := officePriorityPtr(it); prio > 0 && !(replaced != nil && replaced[it.ID] && it.Studio.Phase == "stopped") {
			s.floor[prefs.levelForPtr(it)][prio]++
		}
	}
	if len(recent) > 1 {
		// Sort lightweight L1-resident timestamp keys and apply in-place via cycle permutation instead of touching 344-byte BotItem structs during sort.
		orderPtr := wallOrderPool.Get().(*[]wallOrderKey)
		order := *orderPtr
		if cap(order) < len(recent) {
			order = make([]wallOrderKey, len(recent))
		} else {
			order = order[:len(recent)]
		}
		for i := range recent {
			it := &recent[i]
			order[i] = wallOrderKey{
				idx:    i,
				upSec:  it.UpdatedAt.Unix(),
				upNsec: int32(it.UpdatedAt.Nanosecond()),
				crSec:  it.CreatedAt.Unix(),
				crNsec: int32(it.CreatedAt.Nanosecond()),
			}
		}
		slices.SortStableFunc(order, func(a, b wallOrderKey) int {
			if a.upSec != b.upSec {
				if b.upSec < a.upSec {
					return -1
				}
				return 1
			}
			if a.upNsec != b.upNsec {
				if b.upNsec < a.upNsec {
					return -1
				}
				return 1
			}
			if a.crSec != b.crSec {
				if b.crSec < a.crSec {
					return -1
				}
				return 1
			}
			if a.crNsec != b.crNsec {
				if b.crNsec < a.crNsec {
					return -1
				}
				return 1
			}
			return strings.Compare(recent[b.idx].ID, recent[a.idx].ID)
		})
		for i := range order {
			if order[i].idx < 0 || order[i].idx == i {
				order[i].idx = -1
				continue
			}
			tmp := recent[i]
			dst := i
			for {
				src := order[dst].idx
				order[dst].idx = -1
				if src == i {
					recent[dst] = tmp
					break
				}
				recent[dst] = recent[src]
				dst = src
			}
		}
		*orderPtr = order[:0]
		wallOrderPool.Put(orderPtr)
	}
	s.all = recent
	s.recent = recent[:min(len(recent), len(s.levels))]
	for i := range s.recent {
		s.levels[i] = prefs.levelForPtr(&s.recent[i])
	}
	return s
}

func studioLiveBoard(cx *core.Scope, rendered *uint64, snapshot func(time.Time) wallStats, connection func() string, ready func() bool, roomName func(string, int) string, projectLabel func(string) string, assign, openControlRoom, closeBoard func(), open func(string, int)) core.Node {
	clock := core.NewSignal(cx, time.Now())
	day := core.NewSignal(cx, clock.GetUntracked().Format("2006-01-02"))
	rates := core.NewSignal(cx, [30]int{})
	last := *rendered
	var tick func()
	tick = func() {
		cx.AfterFunc(time.Second, func() {
			now := time.Now()
			elapsed := now.Sub(clock.GetUntracked()).Seconds()
			history := rates.GetUntracked()
			if elapsed > 0 && elapsed < 2.5 {
				copy(history[:], history[1:])
				history[len(history)-1] = int(float64(*rendered-last)/elapsed + .5)
			} else {
				history = [30]int{}
			}
			rates.Set(history)
			last = *rendered
			clock.Set(now)
			day.Set(now.Format("2006-01-02"))
			tick()
		})
	}
	tick()
	// Keep the per-second telemetry tick independent of task aggregation.
	data := core.NewMemoFunc(cx, func() wallStats { _ = day.Get(); return snapshot(time.Now()) }, func(a, b wallStats) bool { return false })
	ink := func() core.Color { return core.RGB(0xedf6ff) }
	status := func() core.Color {
		if connection() != "connected" {
			return core.RGB(0xff938e)
		}
		if !ready() {
			return motion.Gilt()
		}
		return core.RGB(0x66e7cb)
	}
	fill := core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0)}
	selectedFloor := core.NewSignal(cx, -1)
	mode := core.NewSignal(cx, 0)
	var hits []wallHit
	press := func(hit wallHit) {
		if hit.id != "" {
			open(hit.id, mode.Get())
		} else if selectedFloor.Get() == hit.level {
			selectedFloor.Set(-1)
		} else {
			selectedFloor.Set(hit.level)
		}
	}
	page := core.NewSignal(cx, 0)
	animation := animateTower(cx, mode, selectedFloor, func() int { return data.GetUntracked().level }, func() bool { return ready() && connection() == "connected" })
	taskRows := core.NewMemoFunc(cx, func() []wallRow {
		s := data.Get()
		m := mode.Get()
		if m == 4 {
			return nil
		}
		result := wallRows(cx, s.all, m, projectLabel, roomName)
		switch m {
		case 1:
			if len(result) == 0 {
				result = append(result, wallRow{title: s.project, detail: locales.StudioEmpty(cx), value: locales.StudioIdle(cx)})
				for _, p := range s.projects {
					if p.Name != s.project {
						result = append(result, wallRow{title: p.Name, detail: p.DefaultBranch, value: locales.StudioIdle(cx)})
					}
				}
			}
		case 2:
			if len(result) == 0 {
				for _, p := range s.staffList {
					status := locales.StudioIdle(cx)
					if p.OffDuty {
						status = locales.StudioOffDuty(cx)
					}
					result = append(result, wallRow{title: p.Name, detail: fmt.Sprintf("%dF  /  %s    ·    %s", p.Level+1, roomName(p.Room, p.Level), p.Skill), value: status})
				}
			}
			if len(result) == 0 {
				for level, f := range s.desks[:s.floors] {
					var depts []string
					for _, r := range rooms {
						if studio.DeskCapacity(level, r.id, protocol.MaxStudioHires) > 0 {
							depts = append(depts, roomName(r.id, level))
						}
					}
					mid := (len(depts) + 1) / 2
					result = append(result, wallRow{title: studioFloorLabel(cx, s.kind, level), detail: strings.Join(depts[:mid], "  ·  "), second: strings.Join(depts[mid:], "  ·  "), value: fmt.Sprintf("%d / %d", f.occupied, f.capacity)})
				}
			}
		}
		return result
	}, func(a, b []wallRow) bool { return false })
	rows := core.NewMemoFunc(cx, func() []wallRow {
		result := taskRows.Get()
		if mode.Get() == 3 {
			s := data.Get()
			_ = clock.Get()
			sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
			metrics.Read(sample)
			result = append([]wallRow{
				{title: locales.StudioLiveSync(cx), detail: runtime.Version() + "   ·   " + runtime.GOOS + " / " + runtime.GOARCH, value: fmt.Sprintf("%d CPU", runtime.NumCPU())},
				{title: locales.StudioHeap(cx), detail: fmt.Sprintf("%d goroutines", runtime.NumGoroutine()), value: fmt.Sprintf("%.1f MiB", float64(sample[0].Value.Uint64())/(1<<20))},
			}, result...)
			if len(s.all) == 0 {
				result = append(result, wallRow{title: locales.StudioWallTurns(cx), detail: locales.StudioNoUsage(cx), value: "—"})
			}
		}
		return result
	}, func(a, b []wallRow) bool { return false })
	return core.View{TestID: "studio-live-board", Style: fill.Merge(core.Style{Background: core.RGB(0x040d21), Gradients: []core.Gradient{core.LinearGradient(156, core.RGB(0x06142c), core.RGB(0x0a294c), core.RGB(0x030e25))}}), Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(64), Gap: 12, Padding: core.Symmetric(0, 20)}, StyleFunc: func() core.Style { return core.Style{Margin: core.Edges{Top: max(8, cx.Env().TitleBar().Top)}} }, Children: []core.Node{
			core.Canvas{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), PointerEvents: core.PointerEventsNone}, Draw: func(d *core.Drawing, size core.Size) {
				title := locales.StudioLiveBoard(cx)
				if size.Width > 710 {
					title = "YLDM   /   " + title
				}
				wallMasthead(d, size, title)
			}},
			motion.IconButton{TestID: "studio-live-close", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: closeBoard},
			core.Show{When: func() bool { return openControlRoom != nil }, Then: func(cx *core.Scope) core.Node {
				return motion.Button{
					TestID:    "studio-live-control-room",
					LabelFunc: func() string { return locales.StudioControlRoom(cx) },
					OnPress:   func(core.PressEvent) { openControlRoom() },
					Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(30), Padding: core.Symmetric(0, 10), CornerRadius: 12, Background: core.RGBA(0x77e6cc, .16), BorderWidth: 1, BorderColor: core.RGBA(0x77e6cc, .42)},
					Children:  []core.Node{theme.Icon(lucide.Radio, 14, func() core.Color { return core.RGB(0x77e6cc) }), theme.Textf(func() string { return locales.StudioControlRoom(cx) }, 12, ui.Semibold, func() core.Color { return core.RGB(0xffffff) })},
				}
			}},
			theme.Textf(func() string {
				if connection() != "connected" {
					return locales.DaemonNotConnected(cx)
				}
				if !ready() {
					return locales.StudioSyncing(cx)
				}
				return "●  " + locales.StudioLiveSync(cx)
			}, 13, ui.Medium, status),
			core.Show{When: func() bool { return cx.Env().Window().Width > 980 }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "studio-live-fps", Children: []core.Node{theme.Textf(func() string {
					if n := rates.Get()[29]; n > 0 {
						return fmt.Sprintf("%d FPS", n)
					}
					return "— FPS"
				}, 13, ui.Medium, ink)}}
			}},
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{When: func() bool { return cx.Env().Window().Width > 660 }, Then: func(cx *core.Scope) core.Node {
				return theme.Textf(func() string { return clock.Get().Format("2006.01.02    15:04:05") }, 16, ui.Semibold, ink)
			}},
		}},
		wallTabs(cx, mode, page, rows, ink, assign, func() bool { return len(data.Get().all) > 0 || mode.Get() == 4 }),
		core.Canvas{TestID: "studio-live-data", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Label: locales.StudioOperations(cx), Draw: func(d *core.Drawing, size core.Size) {
			hits = nil
			if connection() != "connected" || !ready() {
				label := locales.StudioSyncing(cx)
				if connection() != "connected" {
					label = locales.DaemonNotConnected(cx)
				}
				font := core.Font{Size: 20, Weight: core.FontWeightSemibold}
				d.SetFillColor(status()).FillText(label, (float32(size.Width)-d.TextMetrics(label, font).Width)/2, float32(size.Height)/2, font)
				return
			}
			s := data.Get()
			if mode.Get() == 4 || (mode.Get() == 0 && len(s.all) == 0) {
				hits = drawWall(cx, d, size, s, roomName, clock.Get(), true, rates.Get(), selectedFloor.Get(), animation())
				return
			}
			if mode.Get() == 5 && len(rows.Get()) > 0 {
				hits = drawNetwork(cx, d, size, rows.Get(), page.Get(), animation(), s.accounts)
				return
			}
			if mode.Get() != 0 {
				hits = drawWallRows(cx, d, size, rows.Get(), page.Get())
				return
			}
			hits = drawWall(cx, d, size, s, roomName, time.Now(), false, [30]int{}, selectedFloor.Get(), animation())
		}, OnPress: func(e core.PressEvent) {
			for _, hit := range hits {
				if y := float32(e.Position.Y); y >= hit.y && y < hit.end {
					// A task opens from anywhere on its line, a floor only from its own column.
					if x := float32(e.Position.X); hit.id == "" && (x < hit.left || x > hit.right) {
						continue
					}
					press(hit)
					return
				}
			}
		}, OnAccessibilityAction: func(e core.CanvasActionEvent) {
			for _, hit := range hits {
				if hit.node == e.NodeID {
					press(hit)
					return
				}
			}
		}},
	}}
}

type wallHit struct {
	y, end, left, right float32
	level               int
	id                  string
	node                string // The accessible element's ID.
}

// name gives a drawn row an accessible element at its place on the canvas. A row that opens nothing reads as text.
func (hit *wallHit) name(d *core.Drawing, node, label, detail string, role core.Role, selected bool) {
	hit.node = node
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	d.Node(core.CanvasNode{ID: node, Role: role, Label: flat(label), ValueText: flat(detail), Selected: selected,
		Bounds: core.Bounds{Origin: core.Point{X: core.Points(hit.left), Y: core.Points(hit.y)}, Size: core.Size{Width: core.Points(hit.right - hit.left), Height: core.Points(hit.end - hit.y)}}})
}

func drawWall(cx *core.Scope, d *core.Drawing, size core.Size, s wallStats, roomName func(string, int) string, now time.Time, overview bool, rates [30]int, selected int, m towerMotion) []wallHit {
	w, h := float32(size.Width), float32(size.Height)
	if w < 1 || h < 1 {
		return nil
	}
	focus := s.level
	if selected >= 0 {
		focus = selected
	}
	focus = min(focus, s.floors-1)
	var hits []wallHit
	k := min(w/1100, h/580, 2)
	compact := w < 680
	w, h = w/k, h/k
	d.Save().Scale(k, k)
	defer d.Restore()
	const white = 0xeff7ff
	const muted = 0x9ab4d0

	const rail = 0x1a4265
	colors := [5]uint32{0x62e2c2, 0xa7b9db, 0xff8f92, 0xffd488, 0x74c9ff}
	names := [5]string{locales.StudioTodayDone(cx), locales.StudioQueuedTask(cx), locales.StudioIssues(cx), locales.StudioApprovals(cx), locales.StudioRunning(cx)}
	box := func(x, y, width, height, r float32, color uint32) {
		d.SetFillColor(core.RGB(color)).BeginPath().RoundRect(x, y, width, height, r).Fill()
	}
	text := func(label string, x, y, size, width float32, color uint32) {
		font := core.Font{Size: core.Points(size), Weight: core.FontWeightSemibold}
		d.Save().BeginPath().Rect(x, y-size, width, size*2).Clip().SetFillColor(core.RGB(color)).FillText(label, x, y, font).Restore()
	}
	margin := float32(20)
	panel := func(x, y, width, height float32, label string) {
		d.SetFillColor(core.RGBA(0x0b2545, .73)).BeginPath().Rect(x, y, width, height).Fill()
		d.SetFillColor(core.RGBA(0x134775, .55)).BeginPath().Rect(x, y, width, 36).Fill()
		wallLine(d, core.RGB(0x1e5780), 1, x, y+height, x, y, x+width, y, x+width, y+height, x, y+height)
		wallLine(d, core.RGB(wallCyan), 2, x, y+11, x, y, x+26, y)
		wallLine(d, core.RGB(0x368ccd), 1.5, x+width-17, y+height, x+width, y+height, x+width, y+height-9)
		for i := range 3 {
			a := x + width - 39 + float32(i)*8
			wallShape(d, core.RGBA(wallCyan, .3+.25*float32(i)), a, y+23, a+4, y+23, a+10, y+13, a+6, y+13)
		}
		text(label, x+15, y+22, 16, width-65, white)
	}
	tile := func(x, y, width float32, name, value string, tint uint32) {
		text(name, x, y, 14, width, muted)
		text(value, x, y+32, 29, width, tint)
	}
	side := w * .273
	rx := w - margin - side
	bottom := h * .725
	active := len(s.all) > 0 && !overview
	topH := bottom * .435
	mid := topH + 14
	count, used := 0, 0
	for _, f := range s.desks[:s.floors] {
		count += f.capacity
		used += f.occupied
	}
	panel(margin, 0, side, topH, locales.StudioOperations(cx))
	if active {
		for i, n := range []int{s.running, s.decisions, s.blocked, s.today} {
			p := []int{4, 3, 2, 0}[i]
			tile(margin+19+float32(i%2)*side*.49, 57+float32(i/2)*(topH-36)/2, side*.45, names[p], fmt.Sprint(n), colors[p])
		}
	} else {
		x, y := margin+side*.265, (topH+36)/2
		radius := min(side*.166, (topH-60)*.405)
		fraction := float32(used) / float32(max(1, count))
		for i := range 48 {
			if float32(i) >= 48*easeTower(m.seconds/.84) {
				break
			}
			a := float32(i)*math.Pi/24 - math.Pi/2
			tint := uint32(0x24527b)
			if float32(i)/48 < fraction {
				tint = wallMint
			}
			d.SetStrokeColor(core.RGB(tint)).SetLineWidth(7).BeginPath().Arc(x, y, radius, a, a+.096, false).Stroke()
		}
		d.SetStrokeColor(core.RGB(wallCyan)).SetLineWidth(1).BeginPath().Arc(x, y, radius-9, 0, 2*math.Pi, false).Stroke()
		label := fmt.Sprintf("%.0f%%", fraction*100)
		font := core.Font{Size: 22, Weight: core.FontWeightSemibold}
		d.SetFillColor(core.RGB(wallIce)).FillText(label, x-d.TextMetrics(label, font).Width/2, y, font)
		tile(margin+side*.53, topH*.34, side*.45, locales.StudioDeskCapacity(cx), fmt.Sprint(count), wallCyan)
		tile(margin+side*.53, topH*.34+(topH-36)/2, side*.45, locales.StudioAssignedDesks(cx), fmt.Sprint(used), wallMint)
	}
	title := locales.StudioFloorOverview(cx)
	if active {
		title = locales.StudioFloorWork(cx)
	}
	panel(margin, mid, side, bottom-mid, title)
	// Rows keep the five-floor spacing down to three floors, so a small company does not stretch its rows.
	lineH := (bottom - mid - 52) / float32(max(s.floors, 3))
	peak := 1
	for i, f := range s.desks[:s.floors] {
		if active {
			row := s.floor[i]
			peak = max(peak, row[1]+row[2]+row[3]+row[4])
		} else {
			peak = max(peak, f.capacity)
		}
	}
	for i, f := range s.desks[:s.floors] {
		y := mid + 46 + lineH*(float32(i)+.24)
		tint := uint32(wallBlue)
		hits = append(hits, wallHit{y: (y - lineH*.42) * k, end: (y + lineH*.58) * k, left: margin * k, right: (margin + side) * k, level: i})
		if i == focus {
			d.SetFillColor(core.RGBA(wallMint, .08)).BeginPath().Rect(margin+2, y-lineH*.42, side-4, lineH).Fill()
			tint = wallMint
		}
		text(studioFloorLabel(cx, s.kind, i), margin+15, y, 14, side-66, white)
		x := margin + 16
		span := (side - 32) * easeTower((m.seconds-.065*float32(i))/.74)
		box(x, y+12, span, 5, 1, rail)
		n := f.capacity
		if active {
			n = 0
			for _, p := range []int{4, 3, 2, 1} {
				v := s.floor[i][p]
				if v > 0 {
					box(x+span*float32(n)/float32(peak), y+12, span*float32(v)/float32(peak), 5, 1, colors[p])
				}
				n += v
			}
		} else {
			for j := 0; j < n; j++ {
				c := tint
				if j < f.occupied {
					c = wallGold
				}
				box(x+float32(j)*span/float32(peak), y+12, max(0, span/float32(peak)-2), 5, 0, c)
			}
		}
		text(fmt.Sprint(n), margin+side-45, y, 15, 44, tint)
		hits[len(hits)-1].name(d, fmt.Sprintf("studio-live-floor-%d", i+1), studioFloorLabel(cx, s.kind, i), fmt.Sprint(n), core.RoleButton, i == selected)
	}
	center := w / 2
	space := w - 2*(side+margin)
	bands := drawOfficeTower(d, margin+side, 33, space, bottom-39, focus, s.floors, m)
	for _, b := range bands {
		b.left *= k
		b.right *= k
		b.y *= k
		b.end *= k
		hits = append(hits, b)
	}
	location := fmt.Sprintf("%02dF   /   %s", s.level+1, s.room)
	if selected >= 0 {
		location = studioFloorLabel(cx, s.kind, focus)
	}
	font := core.Font{Size: 19, Weight: core.FontWeightSemibold}
	d.SetFillColor(core.RGB(wallMint)).FillText(location, center-d.TextMetrics(location, font).Width/2, 23, font)
	if selected >= 0 {
		panel(rx, 0, side, topH, locales.StudioFloorOverview(cx))
		row, f := s.floor[focus], s.desks[focus]
		tile(rx+17, 62, side-32, locales.StudioAssignedDesks(cx), fmt.Sprintf("%d / %d", f.occupied, f.capacity), wallCyan)
		text(fmt.Sprintf("%s  %d     /     %s  %d", locales.StudioRunning(cx), row[4], locales.StudioApprovals(cx), row[3]), rx+17, topH-32, 14, side-32, wallGold)
	} else {
		panel(rx, 0, side, topH, locales.StudioWallProjects(cx))
		text(s.project, rx+17, 64, 20, side-32, white)
		status := locales.StudioNoOrders(cx)
		if len(s.all) > 0 {
			queued := 0
			for _, f := range s.floor {
				queued += f[1]
			}
			status = fmt.Sprintf("%s  %d", locales.StudioQueuedTask(cx), queued)
		}
		text(status, rx+17, 94, 14, side-30, wallGold)
		box(rx+16, topH-65, side-32, 1, 0, rail)
		text(locales.StudioStaff(cx), rx+17, topH-32, 15, side*.55, muted)
		text(fmt.Sprint(s.staff), rx+side-80, topH-33, 27, 74, wallCyan)
	}
	chart := locales.StudioFrameRate(cx)
	if active {
		chart = locales.StudioWeekDone(cx)
	}
	panel(rx, mid, side, bottom-mid, chart)
	base := bottom - 31
	rangeH := bottom - mid - 106
	for n := range 4 {
		y := base - float32(n)*rangeH/3
		wallLine(d, core.RGB(rail), 1, rx+15, y, rx+side-15, y)
	}
	if active {
		high := max(1, slices.Max(s.week[:]))
		step := (side - 24) / 7
		for i, n := range s.week {
			x := rx + 12 + (float32(i)+.5)*step
			bar := max(2, rangeH*float32(n)/float32(high)*easeTower((m.seconds-.06*float32(i))/.62))
			tint := uint32(wallBlue)
			if i == 6 {
				tint = wallMint
			}
			box(x-step*.24, base-bar, step*.48, bar, 1, tint)
			text(fmt.Sprint(n), x-5, base-bar-12, 13, step, white)
			text(now.AddDate(0, 0, i-6).Format("01/02"), x-15, base+15, 11, step, muted)
		}
	} else {
		high := float32(max(60, slices.Max(rates[:])))
		fps := "—"
		if n := rates[len(rates)-1]; n > 0 {
			fps = fmt.Sprint(n)
		}
		text(fps+" FPS", rx+15, mid+60, 19, side-30, wallCyan)
		step := (side - 34) / 29
		d.Save().BeginPath().Rect(rx+9, mid+64, (side-18)*easeTower(m.seconds/.92), bottom-mid-68).Clip()
		for i, n := range rates {
			if n <= 0 {
				continue
			}
			x := rx + 17 + float32(i)*step
			y := base - rangeH*float32(n)/high
			if i > 0 && rates[i-1] > 0 {
				prev := base - rangeH*float32(rates[i-1])/high
				wallShape(d, core.RGBA(0x149cff, .22), x-step, base, x-step, prev, x, y, x, base)
				wallLine(d, core.RGB(wallCyan), 2, x-step, prev, x, y)
			}
			box(x-1.7, y-1.7, 3.4, 3.4, 1, wallMint)
			if i == len(rates)-1 {
				r := float32(6 + 2*math.Sin(float64(m.seconds)*3))
				d.SetFillColor(core.RGBA(wallCyan, .22)).BeginPath().Arc(x, y, r, 0, 2*math.Pi, false).Fill()
			}
		}
		d.Restore()
		for i := range 4 {
			text(fmt.Sprintf("%ds", i*10-30), rx+14+float32(i)*(side-57)/3, base+16, 12, 40, muted)
		}
	}
	y := bottom + 14
	inner := w - margin*2
	heading := locales.StudioRecentUpdates(cx)
	if !active {
		heading = locales.StudioActivity(cx)
	}
	panel(margin, y, inner, h-y-16, heading)
	if !active {
		for i, v := range s.activity {
			if v == "" {
				continue
			}
			py := y + 62 + float32(i)*35
			box(margin+18, py-4, 8, 8, 4, wallMint)
			text(v, margin+40, py, 16, inner-62, white)
		}
		return hits
	}
	if !compact {
		text(fmt.Sprintf("%s   $%.4f", locales.StudioDaily(cx), s.cost), w-margin-337, y+22, 13, 280, muted)
	}
	y += 49
	if len(s.recent) == 0 {
		text(locales.StudioNoWork(cx), margin+18, y+16, 14, inner-36, muted)
	}
	for index, it := range s.recent {
		if y+37 > h-margin {
			break
		}
		p := officePriority(it)
		state := names[p]
		if p == 0 {
			state = locales.StudioClosedItem(cx)
			if it.Studio.Phase == "review" {
				state = locales.StudioAccepted(cx)
			}
		}
		box(margin+16, y, inner-32, 1, 0, rail)
		text(state, margin+18, y+19, 13, 93, colors[p])
		end := w - margin - 97
		if !compact {
			end -= 184
			level := fmt.Sprintf("%dF", s.levels[index]+1)
			text(level+"   "+roomName(it.Studio.Room, s.levels[index]), end+12, y+19, 13, 164, muted)
		}
		title := strings.Join(strings.Fields(it.Title), " ")
		if it.Studio.NativeSwarm {
			title = locales.StudioNative(cx) + "  ·  " + title
		}
		if it.Studio.Swarm {
			title = locales.StudioSwarm(cx) + "  ·  " + title
		}
		text(title, margin+116, y+19, 14, end-margin-117, white)
		stamp := "—"
		if !it.UpdatedAt.IsZero() {
			at := it.UpdatedAt.In(now.Location())
			stamp = at.Format("15:04")
			if at.Year() != now.Year() || at.YearDay() != now.YearDay() {
				stamp = at.Format("01/02")
			}
		}
		text(stamp, w-margin-82, y+19, 12, 51, muted)
		text("›", w-margin-28, y+19, 18, 18, colors[4])
		hit := wallHit{y: y * k, end: (y + 37) * k, left: (margin + 16) * k, right: (w - margin - 16) * k, id: it.ID}
		hit.name(d, "studio-live-task-"+it.ID, title+" · "+state, roomName(it.Studio.Room, s.levels[index]), core.RoleButton, false)
		hits = append(hits, hit)
		y += 37
	}
	return hits
}

type wallRow struct {
	network                          [4]string
	running                          bool
	id, title, detail, second, value string
	state                            string // The assignment's phase in the accessible name, where value holds something else.
	blocked                          bool
	progress                         float32
}

func wallTabs(cx *core.Scope, mode, page *core.Signal[int], rows *core.Memo[[]wallRow], ink func() core.Color, assign func(), showFloors func() bool) core.Node {
	var tabs []core.Node
	for i, name := range []func(*core.Scope) string{locales.StudioWallCompany, locales.StudioWallProjects, locales.StudioWallTeams, locales.StudioWallTech, locales.StudioFloorOverview, locales.StudioNetwork} {
		button := motion.Button{TestID: fmt.Sprintf("studio-wall-%d", i), LabelFunc: func() string { return name(cx) }, Selected: func() bool { return mode.Get() == i }, OnPress: func(core.PressEvent) { mode.Set(i); page.Set(0) }, Style: core.Style{Padding: core.Symmetric(8, 14), CornerRadius: 3}, StyleFunc: func() core.Style {
			if mode.Get() == i {
				return core.Style{Background: core.RGB(0x104579), Borders: core.Edges{Bottom: 2}, BorderColors: core.EdgeColors{Bottom: core.RGB(wallCyan)}}
			}
			return core.Style{}
		}, Children: []core.Node{theme.Textf(func() string { return name(cx) }, 14, ui.Semibold, ink)}}
		if i == 4 {
			tabs = append(tabs, core.Show{When: showFloors, Then: func(cx *core.Scope) core.Node { return button }})
		} else {
			tabs = append(tabs, button)
		}
	}
	tabs = append(tabs, core.View{Style: core.Style{FlexGrow: 1}}, core.Show{When: func() bool { return len(rows.Get()) > 8 }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
			motion.IconButton{TestID: "studio-wall-prev", Icon: lucide.ArrowLeft, LabelFunc: func() string { return locales.StudioWallPrev(cx) }, OnPress: func() { page.Set(max(0, min(page.Get(), (len(rows.Get())-1)/8)-1)) }},
			theme.Textf(func() string {
				count := (len(rows.Get()) + 7) / 8
				return fmt.Sprintf("%d / %d", min(page.Get()+1, count), count)
			}, 13, ui.Medium, ink),
			motion.IconButton{TestID: "studio-wall-next", Icon: lucide.ArrowRight, LabelFunc: func() string { return locales.StudioWallNext(cx) }, OnPress: func() { page.Set(min(page.Get()+1, (len(rows.Get())-1)/8)) }},
		}}
	}})
	tabs = append(tabs, motion.Button{TestID: "studio-wall-assign", LabelFunc: func() string { return locales.StudioNewTask(cx) }, OnPress: func(core.PressEvent) { assign() }, Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 12), CornerRadius: 4, Background: core.RGB(wallCyan)}, Children: []core.Node{theme.Icon(lucide.Plus, 15, func() core.Color { return core.RGB(0x11243c) }), theme.Textf(func() string { return locales.StudioNewTask(cx) }, 14, ui.Semibold, func() core.Color { return core.RGB(0x11243c) })}})
	return core.View{Style: core.Style{Direction: core.Row, Gap: 6, Padding: core.Symmetric(10, 20), AlignItems: core.AlignCenter}, Children: tabs}
}

func wallRows(cx *core.Scope, items []protocol.BotItem, mode int, project func(string) string, room func(string, int) string) []wallRow {
	if mode == 5 {
		return networkRows(cx, items, project, room)
	}
	if mode == 0 {
		return nil
	}
	account := map[string]studioAccounts{}
	if mode == 1 {
		for _, it := range items {
			if it.Studio == nil {
				continue
			}
			id := it.Studio.ProjectID
			a := account[id]
			a.record(it)
			account[id] = a
		}
	}
	var rows []wallRow
	for _, it := range items {
		m := it.Studio
		if m == nil {
			continue
		}
		title := project(m.ProjectID) + "  /  " + it.Title
		row := wallRow{id: it.ID, title: title, state: studioPhase(cx, it), blocked: m.Phase == "stopped" || m.Evidence != nil && m.Evidence.Failure != ""}
		type counts struct{ total, done, running, blocked, queued int }
		groups := map[string]*counts{}
		var names []string
		done, waiting := 0, 0
		for i, t := range m.Tasks {
			name := room(m.Room, m.Level)
			if i < len(m.Hires) && m.Hires[i].Group != "" {
				name = m.Hires[i].Group
			}
			if groups[name] == nil {
				groups[name] = &counts{}
				names = append(names, name)
			}
			c := groups[name]
			c.total++
			switch t.Status {
			case "integrated":
				done++
				c.done++
			case "running":
				c.running++
			case "blocked":
				row.blocked = true
				c.blocked++
			case "queued":
				waiting++
				c.queued++
			}
		}
		switch mode {
		case 1:
			row.second = account[m.ProjectID].summary(cx)
			row.detail = fmt.Sprintf("#%d   ·   %s   ·   %s   ·   %s", it.Number, m.Lead, studioPhase(cx, it), it.UpdatedAt.Local().Format("01/02 15:04"))
			if m.Evidence != nil {
				row.detail += fmt.Sprintf("   ·   +%d  −%d", m.Evidence.Diff.Additions, m.Evidence.Diff.Deletions)
			}
			if len(m.Tasks) > 0 {
				row.progress = float32(done) / float32(len(m.Tasks))
				row.value = fmt.Sprintf("%d / %d", done, len(m.Tasks))
			} else {
				row.value = room(m.Room, m.Level)
			}
			rows = append(rows, row)
		case 2:
			if len(names) == 0 {
				row.title = room(m.Room, m.Level) + "  ·  " + title
				row.detail = m.Lead + "   ·   " + studioPhase(cx, it)
				row.value = it.UpdatedAt.Local().Format("01/02 15:04")
				rows = append(rows, row)
			}
			for _, name := range names {
				c := groups[name]
				v := row
				v.title = name + "  ·  " + title
				v.blocked = c.blocked > 0
				v.detail = fmt.Sprintf("%s %d    ·    %s %d    ·    %s %d", locales.StudioRunning(cx), c.running, locales.StudioQueuedTask(cx), c.queued, locales.StudioBlockedTask(cx), c.blocked)
				v.value = fmt.Sprintf("%d / %d", c.done, c.total)
				v.progress = float32(c.done) / float32(c.total)
				rows = append(rows, v)
			}
		case 3:
			type usage struct {
				count, tokens, failures int
				ms                      int64
				cost                    float64
			}
			byModel := map[string]*usage{}
			var models []string
			for _, c := range m.Charges {
				name := strings.TrimSpace(c.Provider + " " + c.Model)
				if byModel[name] == nil {
					models = append(models, name)
					byModel[name] = &usage{}
				}
				u := byModel[name]
				u.count++
				u.tokens += c.Tokens
				u.ms += c.ElapsedMS
				u.cost += c.USD
				if c.Failed {
					u.failures++
				}
			}
			if len(models) == 0 {
				models = []string{m.Provider + " " + m.Model}
				byModel[models[0]] = &usage{}
			}
			for _, name := range models {
				u := byModel[name]
				v := row
				v.title = name + "   ·   " + it.Title
				v.value = "—"
				if u.cost > 0 {
					v.value = fmt.Sprintf("$%.4f", u.cost)
				}
				v.detail = fmt.Sprintf("%s %d   ·   %s %d", locales.StudioWallTurns(cx), u.count, locales.StudioQueuedTask(cx), waiting)
				tokens := "—"
				if u.tokens > 0 {
					tokens = fmt.Sprint(u.tokens)
				}
				if u.count > 0 {
					v.detail += fmt.Sprintf("   ·   %s %.1fs   ·   %s %.1f%%   ·   %s tokens", locales.StudioWallLatency(cx), float64(u.ms)/float64(u.count)/1000, locales.StudioWallFailures(cx), 100*float64(u.failures)/float64(u.count), tokens)
				}
				v.blocked = v.blocked || u.failures > 0
				rows = append(rows, v)
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b wallRow) int {
		if a.blocked == b.blocked {
			return 0
		}
		if a.blocked {
			return -1
		}
		return 1
	})
	return rows
}

// taskState names a planned task's status, which the board draws as it is stored.
func taskState(cx *core.Scope, status string) string {
	switch status {
	case "running":
		return locales.StudioWorking(cx)
	case "blocked":
		return locales.StudioBlockedTask(cx)
	case "ready":
		return locales.StudioReadyTask(cx)
	case "integrated":
		return locales.StudioIntegratedTask(cx)
	}
	return locales.StudioQueuedTask(cx)
}

// nameRow names row i of a list, with its state or, for a row about no assignment, its value.
func (hit *wallHit) nameRow(d *core.Drawing, i int, row wallRow, detail string) {
	role := core.RoleButton
	if row.id == "" {
		role = core.RoleText
	}
	state := row.state
	if state == "" {
		state = row.value
	} else {
		detail = row.value + " " + detail
	}
	hit.name(d, fmt.Sprintf("studio-live-row-%d", i+1), row.title+" · "+state, detail, role, false)
}

func drawWallRows(cx *core.Scope, d *core.Drawing, size core.Size, rows []wallRow, page int) []wallHit {
	w, h := float32(size.Width), float32(size.Height)
	if w < 160 || h < 120 {
		return nil
	}
	text := func(label string, x, y, px, width float32, tint uint32) {
		d.Save().BeginPath().Rect(x, y-px, width, px*1.5).Clip().SetFillColor(core.RGB(tint)).FillText(label, x, y, core.Font{Size: core.Points(px), Weight: core.FontWeightSemibold}).Restore()
	}
	if len(rows) == 0 {
		text(locales.StudioEmpty(cx), 24, 48, 16, w-48, 0xb1c6d8)
		return nil
	}
	start := min(page, (len(rows)-1)/8) * 8
	height := min(h/8, 100)
	var hits []wallHit
	for i, row := range rows[start:min(start+8, len(rows))] {
		y := float32(i) * height
		tint := uint32(0x66e7cb)
		if row.blocked {
			tint = 0xff938e
		}
		d.SetFillColor(core.RGBA(0x0c3054, .8)).BeginPath().RoundRect(14, y+2, w-28, height-5, 3).Fill()
		d.SetFillColor(core.RGB(tint)).BeginPath().Rect(16, y+8, 3, height-17).Fill()
		if row.second != "" {
			text(row.title, 32, y+height*.24, min(17, height*.24), w-164, 0xf0f5ff)
			text(row.detail, 32, y+height*.54, min(14, height*.21), w-158, 0xb7cce6)
			text(row.second, 32, y+height*.8, min(14, height*.21), w-158, 0xb7cce6)
		} else {
			text(row.title, 32, y+height*.41, min(18, height*.31), w-164, 0xf0f5ff)
			text(row.detail, 32, y+height*.77, min(14, height*.26), w-158, 0xb7cce6)
		}
		text(row.value, w-120, y+height*.52, min(17, height*.3), 100, tint)
		if row.progress > 0 {
			d.SetFillColor(core.RGB(tint)).BeginPath().Rect(w-120, y+height*.72, row.progress*90, 3).Fill()
		}
		hit := wallHit{y: y, end: y + height, left: 14, right: w - 14, id: row.id}
		hit.nameRow(d, start+i, row, row.detail+" "+row.second)
		if row.id != "" {
			hits = append(hits, hit)
		}
	}
	return hits
}

// Keep task edges next to their parent, even when different projects have identical titles.
func networkRows(cx *core.Scope, items []protocol.BotItem, project func(string) string, room func(string, int) string) []wallRow {
	// A revision points to the returned draft. Use the original slot and source, but open the latest ticket.
	type stageKey struct {
		cycle string
		stage int
	}
	type stageHistory struct {
		original protocol.BotItem
		ledger   studioAccounts
	}
	stages := map[stageKey]stageHistory{}
	byID := map[string]string{}
	label := func(m *protocol.StudioMission) string {
		if m.Cycle != "" && m.Stage == len(protocol.StudioCycle)-1 {
			return locales.StudioFinance(cx)
		}
		return room(m.Room, m.Level)
	}
	list := officeItems(items, "")
	for _, it := range list {
		m := it.Studio
		byID[it.ID] = label(m)
		if m.Cycle == "" {
			continue
		}
		key := stageKey{m.Cycle, m.Stage}
		h := stages[key]
		if h.original.ID == "" || it.CreatedAt.Before(h.original.CreatedAt) {
			h.original = it
		}
		h.ledger.record(it)
		stages[key] = h
	}
	// Only the view's copy receives the original timestamp. Keep the live item's ID and revision history intact.
	for i, it := range list {
		if m := it.Studio; m.Cycle != "" {
			list[i].CreatedAt = stages[stageKey{m.Cycle, m.Stage}].original.CreatedAt
		}
	}
	slices.SortStableFunc(list, func(a, b protocol.BotItem) int { return a.CreatedAt.Compare(b.CreatedAt) })
	var rows []wallRow
	for _, it := range list {
		m := it.Studio
		if m.Phase == "returned" || m.Phase == "cancelled" {
			continue
		}
		var ledger studioAccounts
		previous := m.Previous
		if m.Cycle != "" {
			h := stages[stageKey{m.Cycle, m.Stage}]
			previous, ledger = h.original.Studio.Previous, h.ledger
		} else {
			ledger.record(it)
		}
		from := byID[previous]
		if from == "" {
			from = project(m.ProjectID)
		}
		target := label(m)
		if m.Cycle != "" {
			target = fmt.Sprintf("%02d   %s", m.Stage+1, target)
		}
		cost := fmt.Sprintf("$%.3f", ledger.usd)
		if ledger.unpriced > 0 {
			cost += fmt.Sprintf("   %s %d", locales.StudioUnknownCost(cx), ledger.unpriced)
		}
		if ledger.turns == 0 {
			cost = "—"
		}
		row := wallRow{id: it.ID, title: it.Title, network: [4]string{from, target, m.Lead, studioPhase(cx, it)}, detail: cost, second: fmt.Sprintf("%s  %d", locales.StudioWallTurns(cx), ledger.turns), blocked: officePriority(it) == 2, running: it.Status == protocol.BotItemInProgress}
		if it.Status == protocol.BotItemNeedsYou && m.Phase == "review" {
			row.network[3] = locales.StudioAwaiting(cx)
		}
		rows = append(rows, row)
		for j, t := range m.Tasks {
			who := t.EmployeeID
			if j < len(m.Hires) {
				who = m.Hires[j].Name
			}
			parent := m.Lead
			if t.Lead > 0 && t.Lead <= len(m.Hires) && t.Lead != j+1 {
				parent = m.Hires[t.Lead-1].Name
			}
			depends := target
			if len(t.DependsOn) > 0 {
				depends = fmt.Sprint(t.DependsOn)
			}
			peer := ""
			if t.Reviewer > 0 && t.Reviewer <= len(m.Hires) {
				peer = "↔  " + m.Hires[t.Reviewer-1].Name
			}
			rows = append(rows, wallRow{id: it.ID, title: t.Title, network: [4]string{depends, parent, fmt.Sprintf("#%d   %s", j+1, who), t.Status}, state: taskState(cx, t.Status), second: peer, running: t.Status == "running", blocked: t.Status == "blocked"})
		}
	}
	return rows
}

func drawNetwork(cx *core.Scope, d *core.Drawing, size core.Size, rows []wallRow, page int, m towerMotion, accounts studioAccounts) []wallHit {
	w, h := float32(size.Width), float32(size.Height)
	if w < 320 || h < 180 || len(rows) == 0 {
		return nil
	}
	text := func(s string, x, y, width, px float32, tint uint32) {
		d.Save().BeginPath().Rect(x, y-px, width, px*1.5).Clip().SetFillColor(core.RGB(tint)).FillText(s, x, y, core.Font{Size: core.Points(px), Weight: core.FontWeightSemibold}).Restore()
	}
	cell := (w - 32) / 4
	for j, title := range []string{locales.StudioFlowSource(cx), locales.StudioFlowTarget(cx), locales.StudioFlowOwner(cx), locales.StudioFlowResult(cx)} {
		text(title, 26+float32(j)*cell, 22, cell-20, 13, wallCyan)
	}
	text(accounts.summary(cx), 26, h-10, w-48, 13, wallGold)
	height := min(100, (h-66)/8)
	first := min(page, (len(rows)-1)/8) * 8
	var hits []wallHit
	for i, r := range rows[first:min(first+8, len(rows))] {
		y := float32(i)*height + 32
		accent := uint32(0x86a8cc)
		if r.running {
			accent = wallCyan
		} else if r.blocked {
			accent = 0xff918a
		} else if r.network[3] == locales.StudioAwaiting(cx) {
			accent = wallGold
		} else if r.network[3] == locales.StudioAccepted(cx) {
			accent = 0x66e7cb
		}
		for j, v := range r.network {
			x := 16 + float32(j)*cell
			d.SetFillColor(core.RGBA(0x0c3054, .82)).BeginPath().RoundRect(x, y+2, cell-24, height-6, 5).Fill()
			d.SetFillColor(core.RGBA(accent, .65)).BeginPath().Rect(x, y+6, 2, height-14).Fill()
			color := uint32(0xf0f5ff)
			if j == 3 {
				color = accent
			}
			text(v, x+10, y+height*.43, cell-40, min(16, height*.27), color)
			detail := [4]string{r.title, "", r.second, r.detail}
			text(detail[j], x+10, y+height*.78, cell-40, min(13, height*.21), 0x9dbedd)
			if j < 3 {
				start := x + cell - 24
				mid := y + height*.5
				d.SetFillColor(core.RGBA(accent, .45)).BeginPath().Rect(start, mid, 24, 1).Fill()
				if r.running && !m.reduced {
					d.SetFillColor(core.RGB(accent)).BeginPath().Rect(start+float32(math.Mod(float64(m.seconds)*22, 19)), mid-1, 5, 3).Fill()
				}
				text("›", start+14, mid+5, 10, 16, accent)
			}
		}
		hit := wallHit{y: y, end: y + height, left: 16, right: 16 + 4*cell - 24, id: r.id}
		r.state = cmp.Or(r.state, r.network[3])
		hit.nameRow(d, first+i, r, r.network[1]+" · "+r.network[2])
		hits = append(hits, hit)
	}
	return hits
}
