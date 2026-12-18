package screens

import (
	"fmt"
	"github.com/yldm/kaji/apps/kaji/internal/ui/studio"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

type floorDesks struct{ occupied, capacity int }

func wallOccupancy(staff []protocol.StudioEmployee) [protocol.StudioFloors]floorDesks {
	var desks [protocol.StudioFloors]floorDesks
	for level := range desks {
		for _, r := range rooms {
			desks[level].capacity += studio.DeskCapacity(level, r.id)
		}
	}
	type place struct {
		level, seat int
		room        string
	}
	used := map[place]bool{}
	for _, p := range staff {
		key := place{p.Level, p.Seat, p.Room}
		if p.OffDuty || p.Level < 0 || p.Level >= len(desks) || p.Seat < 0 || p.Seat >= studio.DeskCapacity(p.Level, p.Room) || used[key] {
			continue
		}
		used[key] = true
		desks[p.Level].occupied++
	}
	return desks
}

type wallStats struct {
	desks         [protocol.StudioFloors]floorDesks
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

func wallSnapshot(items []protocol.BotItem, prefs officeFloors, total officeSummary, now time.Time) wallStats {
	s := wallStats{officeSummary: total, recent: officeItems(items, "")}
	for _, it := range officeQueue(s.recent) {
		s.floor[prefs.levelFor(it)][officePriority(it)]++
	}
	for i := range s.week {
		day := now.AddDate(0, 0, i-6)
		for _, it := range s.recent {
			if acceptedToday(it, day) {
				s.week[i]++
			}
		}
	}
	slices.SortStableFunc(s.recent, func(a, b protocol.BotItem) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	s.all = s.recent
	s.recent = s.recent[:min(len(s.recent), len(s.levels))]
	for i, it := range s.recent {
		s.levels[i] = prefs.levelFor(it)
	}
	return s
}

func studioLiveBoard(cx *core.Scope, rendered *uint64, snapshot func(time.Time) wallStats, connection func() string, ready func() bool, roomName func(string, int) string, projectLabel func(string) string, assign, closeBoard func(), open func(string, int)) core.Node {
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
	var hits []wallHit
	mode := core.NewSignal(cx, 0)
	page := core.NewSignal(cx, 0)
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
				for level, f := range s.desks {
					var depts []string
					for _, r := range rooms {
						if studio.DeskCapacity(level, r.id) > 0 {
							depts = append(depts, roomName(r.id, level))
						}
					}
					mid := (len(depts) + 1) / 2
					result = append(result, wallRow{title: floorLabel(cx, level), detail: strings.Join(depts[:mid], "  ·  "), second: strings.Join(depts[mid:], "  ·  "), value: fmt.Sprintf("%d / %d", f.occupied, f.capacity)})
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
	return core.View{TestID: "studio-live-board", Style: fill.Merge(core.Style{Background: core.RGB(0x081326), Gradients: []core.Gradient{core.LinearGradient(156, core.RGB(0x132d4a), core.RGB(0x081527), core.RGB(0x0b192f))}}), Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.All(16)}, StyleFunc: func() core.Style {
			return core.Style{Margin: core.Edges{Top: max(12, cx.Env().TitleBar().Top), Right: min(118, max(0, cx.Env().Window().Width-500))}}
		}, Children: []core.Node{
			motion.IconButton{TestID: "studio-live-close", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: closeBoard},
			ui.Textf(func() string { return locales.StudioLiveBoard(cx) }, 21, ui.Semibold, ink),
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{When: func() bool { return cx.Env().Window().Width > 980 }, Then: func(cx *core.Scope) core.Node {
				return core.Canvas{TestID: "studio-live-fps", Style: core.Style{Width: core.Pt(206), Height: core.Pt(36)}, Draw: func(d *core.Drawing, _ core.Size) {
					h := rates.Get()
					peak := max(60, slices.Max(h[:]))
					for i, n := range h {
						height := max(2, 28*float32(n)/float32(peak))
						c := core.RGB(0x2d4560)
						if n > 0 {
							c = core.RGB(0x70c6ff)
						}
						d.SetFillColor(c).FillRect(float32(i)*4, 32-height, 2.5, height)
					}
					label := "— FPS"
					if h[len(h)-1] > 0 {
						label = fmt.Sprintf("%d FPS", h[len(h)-1])
					}
					d.SetFillColor(ink()).FillText(label, 130, 18, core.Font{Size: 14, Weight: core.FontWeightSemibold})
				}}
			}},
			ui.Textf(func() string {
				if connection() != "connected" {
					return locales.DaemonNotConnected(cx)
				}
				if !ready() {
					return locales.StudioSyncing(cx)
				}
				return "●  " + locales.StudioLiveSync(cx)
			}, 13, ui.Medium, status),
			core.Show{When: func() bool { return cx.Env().Window().Width > 660 }, Then: func(cx *core.Scope) core.Node {
				return ui.Textf(func() string { return clock.Get().Format("01/02    15:04:05") }, 16, ui.Semibold, ink)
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
				drawOfficePulse(cx, d, size, s, rates.Get())
				return
			}
			if mode.Get() != 0 {
				hits = drawWallRows(cx, d, size, rows.Get(), page.Get())
				return
			}
			hits = drawWall(cx, d, size, data.Get(), roomName, time.Now())
		}, OnPress: func(e core.PressEvent) {
			for _, hit := range hits {
				if y := float32(e.Position.Y); y >= hit.y && y < hit.end {
					open(hit.id, mode.Get())
					return
				}
			}
		}},
	}}
}

type wallHit struct {
	y, end float32
	id     string
}

func drawWall(cx *core.Scope, d *core.Drawing, size core.Size, s wallStats, roomName func(string, int) string, now time.Time) []wallHit {
	w, h := float32(size.Width), float32(size.Height)
	if w < 1 || h < 1 {
		return nil
	}
	k := min(w/920, h/580, 1.8)
	compact := w < 680
	if compact {
		k = min(w/410, h/600, 1.35)
	}
	w, h = w/k, h/k
	d.Save().Scale(k, k)
	defer d.Restore()
	const white = 0xeff7ff
	const muted = 0x9ab4d0
	const card = 0x11243c
	const rail = 0x253e58
	colors := [5]uint32{0x62e2c2, 0xa7b9db, 0xff8f92, 0xffd488, 0x74c9ff}
	names := [5]string{locales.StudioTodayDone(cx), locales.StudioQueuedTask(cx), locales.StudioIssues(cx), locales.StudioApprovals(cx), locales.StudioRunning(cx)}
	box := func(x, y, width, height, r float32, color uint32) {
		d.SetFillColor(core.RGB(color)).BeginPath().RoundRect(x, y, width, height, r).Fill()
	}
	text := func(label string, x, y, size, width float32, color uint32) {
		font := core.Font{Size: core.Points(size), Weight: core.FontWeightSemibold}
		d.Save().BeginPath().Rect(x, y-size, width, size*2).Clip().SetFillColor(core.RGB(color)).FillText(label, x, y, font).Restore()
	}
	margin, gap := float32(24), float32(14)
	if compact {
		margin, gap = 12, 8
	}
	inner := w - 2*margin
	cw := (inner - 3*gap) / 4
	for i, n := range []int{s.running, s.decisions, s.blocked, s.today} {
		p := []int{4, 3, 2, 0}[i]
		x := margin + float32(i)*(cw+gap)
		box(x, 0, cw, 94, 13, card)
		box(x+14, 18, 4, 14, 2, colors[p])
		text(names[p], x+24, 25, 13, cw-26, muted)
		text(fmt.Sprint(n), x+14, 62, 33, cw-16, colors[p])
	}
	left := (inner - gap) * .51
	right := inner - gap - left
	y := 94 + gap
	rx := margin + left + gap
	if compact {
		left = inner
		right = inner
		rx = margin
	}
	box(margin, y, left, 180, 14, card)
	text(locales.StudioFloorWork(cx), margin+18, y+25, 16, left-32, white)
	peak := 1
	for _, row := range s.floor {
		peak = max(peak, row[1]+row[2]+row[3]+row[4])
	}
	for i, row := range s.floor {
		py := y + 47 + float32(i)*20
		text(floorLabel(cx, i), margin+18, py, 12, left*.48, white)
		text(fmt.Sprint(row[1]+row[2]+row[3]+row[4]), margin+left-46, py, 14, 42, white)
		x := margin + left*.52
		span := left*.48 - 60
		box(x, py-7, span, 7, 3, rail)
		for _, p := range []int{4, 3, 2, 1} {
			n := span * float32(row[p]) / float32(peak)
			if n > 0 {
				box(x, py-7, n, 7, min(2, n/2), colors[p])
				x += n
			}
		}
	}
	for i, p := range []int{4, 3, 2, 1} {
		step := (left - 32) / 4
		x := margin + 17 + float32(i)*step
		box(x, y+150, 7, 7, 3, colors[p])
		text(names[p], x+12, y+153, 11, step-13, muted)
	}
	if compact {
		y += 180 + gap
	}
	box(rx, y, right, 180, 14, card)
	text(locales.StudioWeekDone(cx), rx+18, y+25, 16, right-32, white)
	high := max(1, slices.Max(s.week[:]))
	step := (right - 24) / 7
	for i, n := range s.week {
		x := rx + 12 + (float32(i)+.5)*step
		bar := float32(n) * 76 / float32(high)
		col := uint32(muted)
		if i == 6 {
			col = colors[0]
		}
		box(x-step*.26, y+135-max(2, bar), step*.52, max(2, bar), 1, rail)
		if n > 0 {
			box(x-step*.26, y+135-bar, step*.52, bar, min(4, bar/2), colors[0])
		}
		text(fmt.Sprint(n), x-5, y+121-bar, 13, step*.75, white)
		text(now.AddDate(0, 0, i-6).Format("01/02"), x-16, y+155, 11, step, col)
	}
	y += 180 + gap
	box(margin, y, inner, h-y-margin, 14, card)
	text(locales.StudioRecentUpdates(cx), margin+18, y+26, 16, inner-36, white)
	if !compact {
		text(fmt.Sprintf("%s   %d     /     %s   $%.4f", locales.StudioStaff(cx), s.staff, locales.StudioDaily(cx), s.cost), w-margin-397, y+26, 13, 389, muted)
	}
	y += 49
	if len(s.recent) == 0 {
		text(locales.StudioNoWork(cx), margin+18, y+16, 14, inner-36, muted)
	}
	var hits []wallHit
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
		hits = append(hits, wallHit{y * k, (y + 37) * k, it.ID})
		y += 37
	}
	return hits
}

type wallRow struct {
	id, title, detail, second, value string
	blocked                          bool
	progress                         float32
}

func wallTabs(cx *core.Scope, mode, page *core.Signal[int], rows *core.Memo[[]wallRow], ink func() core.Color, assign func(), showFloors func() bool) core.Node {
	var tabs []core.Node
	for i, name := range []func(*core.Scope) string{locales.StudioWallCompany, locales.StudioWallProjects, locales.StudioWallTeams, locales.StudioWallTech, locales.StudioFloorOverview} {
		button := motion.Button{TestID: fmt.Sprintf("studio-wall-%d", i), LabelFunc: func() string { return name(cx) }, OnPress: func(core.PressEvent) { mode.Set(i); page.Set(0) }, Style: core.Style{Padding: core.All(9), CornerRadius: 8}, StyleFunc: func() core.Style {
			if mode.Get() == i {
				return core.Style{Background: core.RGB(0x295578)}
			}
			return core.Style{}
		}, Children: []core.Node{ui.Textf(func() string { return name(cx) }, 14, ui.Semibold, ink)}}
		if i == 4 {
			tabs = append(tabs, core.Show{When: showFloors, Then: func(cx *core.Scope) core.Node { return button }})
		} else {
			tabs = append(tabs, button)
		}
	}
	tabs = append(tabs, core.View{Style: core.Style{FlexGrow: 1}}, core.Show{When: func() bool { return len(rows.Get()) > 8 }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
			motion.IconButton{TestID: "studio-wall-prev", Icon: lucide.ArrowLeft, LabelFunc: func() string { return locales.StudioWallPrev(cx) }, OnPress: func() { page.Set(max(0, min(page.Get(), (len(rows.Get())-1)/8)-1)) }},
			ui.Textf(func() string {
				count := (len(rows.Get()) + 7) / 8
				return fmt.Sprintf("%d / %d", min(page.Get()+1, count), count)
			}, 13, ui.Medium, ink),
			motion.IconButton{TestID: "studio-wall-next", Icon: lucide.ArrowRight, LabelFunc: func() string { return locales.StudioWallNext(cx) }, OnPress: func() { page.Set(min(page.Get()+1, (len(rows.Get())-1)/8)) }},
		}}
	}})
	tabs = append(tabs, motion.Button{TestID: "studio-wall-assign", LabelFunc: func() string { return locales.StudioNewTask(cx) }, OnPress: func(core.PressEvent) { assign() }, Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 12), CornerRadius: 8, Background: core.RGB(0xffd488)}, Children: []core.Node{ui.Icon(lucide.Plus, 15, func() core.Color { return core.RGB(0x11243c) }), ui.Textf(func() string { return locales.StudioNewTask(cx) }, 14, ui.Semibold, func() core.Color { return core.RGB(0x11243c) })}})
	return core.View{Style: core.Style{Direction: core.Row, Gap: 10, Padding: core.All(8), AlignItems: core.AlignCenter}, Children: tabs}
}

func wallRows(cx *core.Scope, items []protocol.BotItem, mode int, project func(string) string, room func(string, int) string) []wallRow {
	if mode == 0 {
		return nil
	}
	var rows []wallRow
	for _, it := range items {
		m := it.Studio
		if m == nil {
			continue
		}
		title := project(m.ProjectID) + "  /  " + it.Title
		row := wallRow{id: it.ID, title: title, blocked: m.Phase == "stopped" || m.Evidence != nil && m.Evidence.Failure != ""}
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
		d.SetFillColor(core.RGB(0x142947)).BeginPath().RoundRect(14, y+2, w-28, height-5, 8).Fill()
		d.SetFillColor(core.RGB(tint)).FillRect(16, y+8, 3, height-17)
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
			d.SetFillColor(core.RGB(tint)).FillRect(w-120, y+height*.72, row.progress*90, 3)
		}
		if row.id != "" {
			hits = append(hits, wallHit{y, y + height, row.id})
		}
	}
	return hits
}

// The idle board uses the same desk layout as the scene. Only roster assignments count toward occupancy.
func drawOfficePulse(cx *core.Scope, d *core.Drawing, size core.Size, s wallStats, rates [30]int) {
	w, h := float32(size.Width), float32(size.Height)
	if w < 1 || h < 1 {
		return
	}
	scale := min(w/960, h/540, 1.8)
	w, h = w/scale, h/scale
	d.Save().Scale(scale, scale)
	defer d.Restore()
	const (
		ink   = 0xeff7ff
		muted = 0x9fbad6
		teal  = 0x6ce5cb
		gold  = 0xffd488
		blue  = 0x77caff
		card  = 0x122841
	)
	box := func(x, y, width, height, r float32, c uint32) {
		d.SetFillColor(core.RGB(c)).BeginPath().RoundRect(x, y, width, height, r).Fill()
	}
	text := func(label string, x, y, px, width float32, c uint32) {
		d.Save().BeginPath().Rect(x, y-px, width, px*2).Clip().SetFillColor(core.RGB(c)).FillText(label, x, y, core.Font{Size: core.Points(px), Weight: core.FontWeightSemibold}).Restore()
	}
	total, occupied, peak := 0, 0, 1
	for _, f := range s.desks {
		total += f.capacity
		occupied += f.occupied
		peak = max(peak, f.capacity)
	}
	cw := (w - 90) / 4
	for i, v := range []struct {
		label, value string
		color        uint32
	}{
		{locales.StudioLocation(cx), fmt.Sprintf("%dF  /  %s", s.level+1, s.room), gold},
		{locales.StudioDeskCapacity(cx), fmt.Sprint(total), blue},
		{locales.StudioAssignedDesks(cx), fmt.Sprintf("%d / %d", occupied, total), teal},
		{locales.StudioStaff(cx), fmt.Sprint(s.staff), 0xc0aeff},
	} {
		x := 24 + float32(i)*(cw+14)
		box(x, 0, cw, 90, 14, card)
		box(x+17, 17, 4, 14, 2, v.color)
		text(v.label, x+28, 24, 14, cw-37, muted)
		px := float32(29)
		if i == 0 {
			px = 19
		}
		text(v.value, x+17, 60, px, cw-28, v.color)
	}
	left := (w - 62) * .6
	rx, rw := 38+left, w-62-left
	box(24, 104, left, h-128, 16, card)
	text(locales.StudioFloorOverview(cx), 44, 134, 18, left-210, ink)
	text(locales.StudioDeskCapacity(cx), left-108, 134, 14, 122, muted)
	rh := (h - 193) / float32(len(s.desks))
	for i, f := range s.desks {
		y := 158 + float32(i)*rh
		c := uint32(blue)
		if i == s.level {
			box(36, y, left-24, rh-4, 10, 0x203e59)
			c = gold
		}
		text(floorLabel(cx, i), 51, y+rh*.31, 17, left-148, c)
		text(fmt.Sprint(f.capacity), left-37, y+rh*.31, 18, 54, ink)
		step := (left - 58) / float32(peak)
		for j := 0; j < f.capacity; j++ {
			tint := c
			if j < f.occupied {
				tint = teal
			}
			box(51+float32(j)*step, y+rh*.62, max(1, step-3), min(11, rh*.16), 2, tint)
		}
	}
	split := 104 + (h-142)*.52
	box(rx, 104, rw, split-104, 16, card)
	text(s.project, rx+20, 135, 19, rw-40, ink)
	summary := locales.StudioNoOrders(cx)
	if len(s.all) > 0 {
		summary = fmt.Sprintf("%s %d   ·   %s %d", locales.StudioRunning(cx), s.running, locales.StudioApprovals(cx), s.decisions)
	}
	text(summary, rx+20, 165, 15, rw-40, gold)
	text(locales.StudioActivity(cx), rx+20, split-89, 14, rw-40, muted)
	for i, line := range s.activity {
		text(line, rx+20, split-57+float32(i)*27, 16, rw-40, ink)
	}
	box(rx, split+14, rw, h-split-38, 16, card)
	text(locales.StudioFrameRate(cx), rx+20, split+47, 15, rw-125, muted)
	fps := "—"
	if n := rates[len(rates)-1]; n > 0 {
		fps = fmt.Sprint(n)
	}
	text(fps+" FPS", rx+rw-99, split+47, 17, 90, teal)
	step := (rw - 40) / float32(len(rates))
	limit := float32(max(60, slices.Max(rates[:])))
	for i, v := range rates {
		height := max(2, (h-split-115)*float32(v)/limit)
		tint := uint32(teal)
		if v == 0 {
			tint = 0x3d5977
		}
		box(rx+20+float32(i)*step, h-45-height, step-3, height, 1, tint)
	}
}
