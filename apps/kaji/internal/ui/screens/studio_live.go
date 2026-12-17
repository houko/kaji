package screens

import (
	"fmt"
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

type wallStats struct {
	officeSummary
	floor  [2][5]int // Indexed by officePriority, including queued work.
	week   [7]int
	recent []protocol.BotItem
	upper  [8]bool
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
	s.recent = s.recent[:min(len(s.recent), len(s.upper))]
	for i, it := range s.recent {
		s.upper[i] = prefs.levelFor(it) == 1
	}
	return s
}

func studioLiveBoard(cx *core.Scope, rendered *uint64, snapshot func(time.Time) wallStats, connection func() string, ready func() bool, roomName func(string, bool) string, closeBoard func(), open func(string)) core.Node {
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
	// The clock only updates the header. Host events and local midnight refresh the charts.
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
			hits = drawWall(cx, d, size, data.Get(), roomName, time.Now())
		}, OnPress: func(e core.PressEvent) {
			for _, hit := range hits {
				if y := float32(e.Position.Y); y >= hit.y && y < hit.end {
					open(hit.id)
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

func drawWall(cx *core.Scope, d *core.Drawing, size core.Size, s wallStats, roomName func(string, bool) string, now time.Time) []wallHit {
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
		py := y + 59 + float32(i)*45
		label := []string{locales.StudioGround(cx), locales.StudioAnnex(cx)}[i]
		text(fmt.Sprintf("%dF   %s", i+1, label), margin+18, py, 13, left-94, white)
		text(fmt.Sprint(row[1]+row[2]+row[3]+row[4]), margin+left-46, py, 14, 42, white)
		x := margin + 18
		box(x, py+14, left-36, 7, 3, rail)
		for _, p := range []int{4, 3, 2, 1} {
			n := (left - 36) * float32(row[p]) / float32(peak)
			if n > 0 {
				box(x, py+14, n, 7, min(2, n/2), colors[p])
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
			level := "1F"
			if s.upper[index] {
				level = "2F"
			}
			text(level+"   "+roomName(it.Studio.Room, s.upper[index]), end+12, y+19, 13, 164, muted)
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
