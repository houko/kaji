package screens

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// practiceProject is the new order's choice of no project: the demo team in its practice folder.
	practiceProject = "-"
	// answerShown is how long an answered row says so before it leaves, and answerWait how long it stays for the host to take the answer.
	answerShown = 1500 * time.Millisecond
	answerWait  = 10 * time.Second
	// tapGuard is how long the answers of a row that has just moved ignore a tap meant for what was there.
	tapGuard = 400 * time.Millisecond
	// jumpFrom is the staff a list has before it gets the strip that jumps between its sections.
	jumpFrom = 12
)

// heldAnswer keeps an answered employee where they are, as they were, while the answer shows.
type heldAnswer struct {
	Emp  controlEmployee
	Need controlNeed
	Text string
	At   time.Time
}

// controlPhone is the phone's control room: the desktop's roster and orders as a list, a page for one employee, and the sheet of a new order.
type controlPhone struct {
	*controlDesk
	cx      *core.Scope
	app     *state.AppState
	colors  phone.Colors
	project *core.Signal[string]
	// openOrder shows an order's page.
	openOrder func(id string)

	held  *core.Signal[map[string]heldAnswer]
	moved map[string]time.Time
	// now is the roster on the floors in scope, with the answered employees as they were.
	now  func() []controlEmployee
	byID func() map[string]controlEmployee

	target     *core.Signal[controlTarget]
	recipients *core.Signal[bool]
	check      *core.Signal[string]
}

// studioControlRoomPhone is the Central Control Room as a phone page, and the pages and sheets that open from it. orders builds the company's orders page, which shows while Shell.MoreDetailOpen.
func studioControlRoomPhone(cx *core.Scope, deps controlRoomDeps, project *core.Signal[string], openOrder func(string), orders func(*core.Scope) core.Node) core.Node {
	c := &controlPhone{
		controlDesk: newControlDesk(cx, deps), cx: cx, app: deps.app, colors: phone.ColorsOf(cx), project: project, openOrder: openOrder,
		held: core.NewSignalFunc(cx, map[string]heldAnswer{}, func(a, b map[string]heldAnswer) bool { return false }), moved: map[string]time.Time{},
		target: core.NewSignal(cx, controlTarget{}), recipients: core.NewSignal(cx, false), check: core.NewSignal(cx, ""),
	}
	same := func(a, b []controlEmployee) bool { return reflect.DeepEqual(a, b) }
	live := core.NewMemoFunc(cx, func() []controlEmployee {
		return speakForOrders(c.roster(), func(id string) string {
			if it := deps.find(id); it.Studio != nil {
				return it.Studio.Lead
			}
			return ""
		})
	}, same).Get
	c.now = core.NewMemoFunc(cx, func() []controlEmployee {
		held := c.held.Get()
		var out []controlEmployee
		for _, e := range live() {
			if h, ok := held[e.ID]; ok {
				e = h.Emp
			}
			out = append(out, e)
		}
		return out
	}, same).Get
	c.byID = core.NewMemoFunc(cx, func() map[string]controlEmployee {
		out := map[string]controlEmployee{}
		for _, e := range c.now() {
			out[e.ID] = e
		}
		return out
	}, func(a, b map[string]controlEmployee) bool { return false }).Get

	// An employee who left the roster closes their page.
	staff := c.app.Shell.StaffID
	cx.Effect(func() {
		if id := staff.Get(); id != "" && deps.game.Ready.Get() && deps.game.StaffRead.Get() {
			if _, ok := c.byID()[id]; !ok {
				cx.Untrack(func() { staff.Set("") })
			}
		}
	})
	ordersOpen := c.app.Shell.MoreDetailOpen.Get
	return core.Group{
		core.Show{When: ordersOpen, Then: orders, Else: func(cx *core.Scope) core.Node {
			return core.Group{
				// The list keeps its place under an employee's page.
				core.View{TestID: "control-room-surface", Style: phone.Fill, StyleFunc: func() core.Style {
					if staff.Get() != "" {
						return core.Style{Display: core.DisplayNone}
					}
					return core.Style{}
				}, Children: []core.Node{c.header(cx), c.list(cx)}},
				core.Show{When: func() bool { return staff.Get() != "" }, Then: c.staffPage},
			}
		}},
		c.compose(cx), c.recipient(cx),
	}
}

func (c *controlPhone) online() bool { return phone.Online(c.app) }

func (c *controlPhone) header(cx *core.Scope) core.Node {
	d := c.deps
	floors := core.NewSignal(cx, false)
	name := func() string {
		if c.allFloors.Get() {
			return locales.StudioControlAllFloors(cx)
		}
		return fmt.Sprintf("%dF", d.floorIndex.Get()+1)
	}
	pick := func(level int) {
		c.allFloors.Set(level < 0)
		d.floorIndex.Set(max(0, level))
		floors.Set(false)
	}
	scope := core.Show{When: func() bool { return d.floors() > 1 }, Then: func(cx *core.Scope) core.Node {
		return core.Group{
			phone.ScopeButton(cx, "control-room-floor", name, name, func() { floors.Set(true) }),
			phone.Sheet{TestID: "studio-ctrl-floors", Open: floors.Get, OnClose: func() { floors.Set(false) }, Title: name, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
				sum := summarizeControlRoster(c.roster())
				rows := []core.Node{phone.ActionRow{TestID: "studio-ctrl-floor-all", Text: func() string { return locales.StudioControlAllFloors(cx) }, Checked: c.allFloors.Get, OnPress: func() { pick(-1) }}}
				for l := range d.floors() {
					rows = append(rows, phone.ActionRow{TestID: fmt.Sprintf("studio-ctrl-floor-%d", l+1), Text: func() string { return fmt.Sprintf("%dF", l+1) }, Value: func() string {
						if n := sum.AlertByFloor[l]; n > 0 {
							return locales.InboxNeedsYou(cx) + " " + strconv.Itoa(n)
						}
						return ""
					}, Checked: func() bool { return !c.allFloors.Get() && d.floorIndex.Get() == l }, OnPress: func() { pick(l) }})
				}
				return phone.Actions(cx, rows...)
			})}},
		}
	}}
	return phone.TabHeader(cx, c.app, func() string { return locales.PhoneControlRoom(cx) }, scope,
		phone.HeaderText(cx, "control-room-orders", func() string { return locales.PhoneOrders(cx) }, func() { c.app.Shell.MoreDetailOpen.Set(true) }))
}

// sectionTitle names a section of the list.
func (c *controlPhone) sectionTitle(cx *core.Scope, s controlSection) string {
	switch s {
	case sectionNeeds:
		return locales.InboxNeedsYou(cx)
	case sectionFailed:
		return locales.AttentionFailed(cx)
	case sectionReady:
		return locales.HomeReady(cx)
	case sectionWorking:
		return locales.InboxWorking(cx)
	case sectionIdle:
		return locales.AttentionIdle(cx)
	}
	return locales.StudioTodayDone(cx)
}

func (c *controlPhone) list(cx *core.Scope) core.Node {
	d, colors := c.deps, c.colors
	query, searching := core.NewSignal(cx, ""), core.NewSignal(cx, false)
	// still holds the rows' places while the list is scrolled down or under a finger.
	still, dragging := core.NewSignal(cx, false), false
	// again orders the list anew where it is held, after a pull.
	again := core.NewSignal(cx, 0)
	refreshing := core.NewSignal(cx, false)

	shown := core.NewMemoFunc(cx, func() []controlEmployee {
		floor := -1
		if !c.allFloors.Get() {
			floor = d.floorIndex.Get()
		}
		list, q := filterControlRoster(c.now(), floor, "all"), query.Get()
		if q == "" {
			return list
		}
		return slices.DeleteFunc(list, func(e controlEmployee) bool { return !matchControl(e, c.department(e), q) })
	}, func(a, b []controlEmployee) bool { return reflect.DeepEqual(a, b) }).Get
	var last []controlRow
	seen := 0
	rows := core.NewMemoFunc(cx, func() []controlRow {
		n := again.Get()
		next := arrangeControlRows(last, shown(), still.Get() && n == seen)
		seen = n
		// The answers of a row that has another row above it than before wait out a tap already on its way.
		above := map[string]string{}
		for i := 1; i < len(last); i++ {
			above[last[i].ID] = last[i-1].ID
		}
		if len(last) > 0 {
			for i, r := range next {
				up := ""
				if i > 0 {
					up = next[i-1].ID
				}
				if above[r.ID] != up {
					c.moved[r.ID] = time.Now()
				}
			}
		}
		last = next
		return next
	}, slices.Equal[[]controlRow]).Get
	in := func(s controlSection) func() []string {
		return core.NewMemoFunc(cx, func() []string {
			var ids []string
			for _, r := range rows() {
				if r.Section == s {
					ids = append(ids, r.ID)
				}
			}
			return ids
		}, slices.Equal[[]string]).Get
	}
	done := core.NewMemoFunc(cx, func() []protocol.BotItem {
		if query.Get() != "" {
			return nil
		}
		return ordersAcceptedOn(d.items(), time.Now())
	}, func(a, b []protocol.BotItem) bool { return reflect.DeepEqual(a, b) }).Get
	strip := core.NewMemo(cx, func() bool { return len(c.now()) > jumpFrom }).Get
	roomy := core.NewMemo(cx, func() bool { return len(rows())+len(done()) <= 6 }).Get

	scroll := &core.Ref{}
	var counts [controlSections]func() int
	frames := core.NewSignal(cx, [controlSections]core.Bounds{})
	offset := core.NewSignal(cx, core.Points(0))
	first := func(s controlSection) bool {
		for i := range s {
			if counts[i]() > 0 {
				return false
			}
		}
		return true
	}
	section := func(s controlSection, count func() int, body core.Node) core.Node {
		counts[s] = count
		return core.Show{When: func() bool { return count() > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "studio-ctrl-section-" + strconv.Itoa(int(s)), OnLayout: func(b core.Bounds) {
				frames.Update(func(f [controlSections]core.Bounds) [controlSections]core.Bounds { f[s] = b; return f })
			}, Children: []core.Node{
				core.Show{When: strip, Then: func(*core.Scope) core.Node {
					// The strip names the sections, so a hairline across the page is enough between them.
					return core.Show{When: func() bool { return !first(s) }, Then: func(*core.Scope) core.Node {
						return core.View{Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Top: 12, Bottom: 4}}, StyleFunc: theme.Filled(colors.Line)}
					}}
				}, Else: func(cx *core.Scope) core.Node {
					return phone.SectionHeader(cx, func() string { return c.sectionTitle(cx, s) }, func() string { return strconv.Itoa(count()) })
				}},
				core.View{Children: []core.Node{body}},
			}}
		}}
	}
	kids := []core.Node{
		core.Show{When: func() bool { return counts[sectionNeeds]() == 0 && len(rows()) > 0 && query.Get() == "" }, Then: func(cx *core.Scope) core.Node { return phone.AllClear(cx, "studio-ctrl-clear") }},
	}
	for s := sectionNeeds; s < sectionDone; s++ {
		ids := in(s)
		kids = append(kids, section(s, func() int { return len(ids()) }, core.Each(ids, func(id string) string { return id }, func(cx *core.Scope, id func() string, _ func() int) core.Node {
			return phone.Lined(cx, c.row(cx, id(), roomy))
		})))
	}
	kids = append(kids, section(sectionDone, func() int { return len(done()) }, core.Each(done, func(it protocol.BotItem) string { return it.ID }, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
		return phone.Lined(cx, phone.Row{TestID: "studio-ctrl-done-" + item().ID, Avatar: phone.Avatar{Name: func() string { return item().Studio.Lead }, Badge: func() phone.Badge { return phone.Done }},
			Title: func() string { return item().Title }, Detail: func() string { return c.projectName(cx, item().Studio.ProjectID) + " · " + item().Studio.Lead },
			Place: func() string { return item().UpdatedAt.Local().Format("15:04") }, OnPress: func() { c.openOrder(item().ID) }})
	})))
	kids = append(kids, core.Show{When: func() bool { return len(rows()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return query.Get() == "" && len(c.now()) == 0 }, Then: c.empty, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(28, phone.Inset), AlignItems: core.AlignCenter}, Children: []core.Node{phone.Label(func() string { return locales.StudioControlNoStaff(cx) }, phone.TypeBody, colors.Muted, 2)}}
		}}
	}})

	hold := func() { still.Set(dragging || offset.GetUntracked() > 8) }
	page := phone.Column("studio-ctrl-roster", kids...)
	page.AnchorContent = true
	page.Ref = scroll
	page.OnScroll = func(ev core.ScrollEvent) { offset.Set(ev.Offset.Y); hold() }
	page.OnScrollDragStart = func(core.ScrollEvent) { dragging = true; hold() }
	page.OnScrollDragEnd = func(core.ScrollEvent) { dragging = false; hold() }
	page.Refreshing = refreshing.Get
	page.OnRefresh = func() {
		refreshing.Set(true)
		d.game.Refresh()
		c.app.RefreshAll()
		again.Update(func(n int) int { return n + 1 })
		cx.Run(func() { cx.AfterFunc(700*time.Millisecond, func() { refreshing.Set(false) }) })
	}
	return core.Group{
		core.Show{When: strip, Then: func(cx *core.Scope) core.Node {
			current := core.NewMemo(cx, func() controlSection {
				at, y := controlSection(0), offset.Get()+1
				for s, f := range frames.Get() {
					if counts[s]() > 0 && f.Origin.Y <= y {
						at = controlSection(s)
					}
				}
				for counts[at]() == 0 && at < sectionDone {
					at++
				}
				return at
			}).Get
			return c.strip(cx, counts, current, query, searching, func(s controlSection) {
				scroll.ScrollTo(core.Point{Y: max(0, frames.GetUntracked()[s].Origin.Y)}, true)
			})
		}},
		page,
	}
}

// strip jumps between the sections of a long list, and turns into its search.
func (c *controlPhone) strip(cx *core.Scope, counts [controlSections]func() int, current func() controlSection, query *core.Signal[string], searching *core.Signal[bool], jump func(controlSection)) core.Node {
	colors := c.colors
	search := func() string { return locales.SidebarSearch(cx) }
	return core.View{TestID: "studio-ctrl-strip", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 6}, Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
	}, Children: []core.Node{
		core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				theme.Icon(lucide.Search, 18, colors.Faint),
				ui.Input{TestID: "studio-ctrl-search-field", AutoFocus: true, Value: query.Get, OnChange: query.Set, PlaceholderFunc: search, LabelFunc: search,
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pt(phone.Target), FontSize: 16, BorderWidth: core.Zero}, StyleFunc: func() core.Style { return core.Style{Background: core.Transparent, BorderColor: core.Transparent} }},
				phone.IconButton{TestID: "studio-ctrl-search-close", Icon: lucide.X, Size: 20, Label: func() string { return locales.ActionClose(cx) }, OnPress: func() { query.Set(""); searching.Set(false) }},
			}
		}, Else: func(cx *core.Scope) core.Node {
			var tabs []core.Node
			for s := range controlSections {
				tabs = append(tabs, core.Show{When: func() bool { return counts[s]() > 0 }, Then: func(cx *core.Scope) core.Node {
					on := func() bool { return current() == s }
					tint := func() core.Color {
						if on() {
							return colors.Text()
						}
						return colors.Faint()
					}
					return base.Button{TestID: "studio-ctrl-jump-" + strconv.Itoa(int(s)), Selected: on, LabelFunc: func() string { return c.sectionTitle(cx, s) + " " + strconv.Itoa(counts[s]()) }, OnPress: func(core.PressEvent) { jump(s) },
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Height: core.Pt(phone.Target)}, Children: []core.Node{
							phone.Label(func() string { return c.sectionTitle(cx, s) }, phone.TypeButton.Merge(core.Style{FontWeight: ui.Medium}), tint, 1),
							phone.Label(func() string { return strconv.Itoa(counts[s]()) }, phone.TypeBody, tint, 1),
							core.Show{When: on, Then: func(*core.Scope) core.Node {
								return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Height: core.Pt(2)}, StyleFunc: theme.Filled(colors.Text)}
							}},
						}}
				}})
			}
			return core.Group{
				core.Scroll{Horizontal: true, HideIndicator: true, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pt(phone.Target)}, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, Gap: 18, Padding: core.Edges{Right: 12}}, Children: tabs}}},
				phone.IconButton{TestID: "studio-ctrl-search", Icon: lucide.Search, Size: 20, Label: search, OnPress: func() { searching.Set(true) }},
			}
		}},
	}}
}

// empty shows while the company has nobody, once the host has said so.
func (c *controlPhone) empty(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return c.deps.game.Ready.Get() && c.online() }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "studio-ctrl-empty", Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Padding: core.Edges{Top: 150, Left: 32, Right: 32}}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(52), Height: core.Pt(52), CornerRadius: 26, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(c.colors.Raised), Children: []core.Node{theme.Icon(lucide.UsersRound, 24, c.colors.Muted)}},
			phone.Label(func() string { return locales.PhoneNoStaff(cx) }, phone.TypeName, c.colors.Text, 0),
			phone.Button{TestID: "studio-ctrl-first-order", Kind: phone.Primary, Text: func() string { return locales.PhoneNewOrder(cx) }, OnPress: func() { c.app.Shell.ComposeOpen.Set(true) }},
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: c.online, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.Edges{Top: 150}}, Children: []core.Node{ui.Spinner{Size: 22, LineWidth: 2, Tint: c.colors.Faint}}}
		}, Else: func(cx *core.Scope) core.Node { return phone.Unreached(cx, c.app) }}
	}}
}

// department is where e sits: the room, with its floor in a company that has more than one.
func (c *controlPhone) department(e controlEmployee) string {
	if e.Standalone {
		return locales.StudioControlStandalone(c.cx)
	}
	return c.place(e.Room, e.Level)
}

func (c *controlPhone) place(room string, level int) string {
	name := c.deps.roomName(room, level)
	if c.deps.floors() > 1 {
		return fmt.Sprintf("%dF · %s", level+1, name)
	}
	return name
}

func (c *controlPhone) projectName(cx *core.Scope, id string) string {
	for _, p := range c.app.Projects.Get() {
		if p.ID == id && id != "" {
			return p.Name
		}
	}
	return locales.StudioPractice(cx)
}

// badge is e's status on their avatar. An answered employee's is what the answer made of it.
func (c *controlPhone) badge(e controlEmployee) phone.Badge {
	if h, ok := c.held.Get()[e.ID]; ok {
		if h.Need.Kind == needAccept {
			return phone.Done
		}
		return phone.Working
	}
	switch controlNeedOf(e).Kind {
	case needPermission, needAccept, needLook:
		return phone.Approve
	case needQuestion, needPlan:
		return phone.Question
	}
	switch controlSectionOf(e) {
	case sectionFailed:
		return phone.Failed
	case sectionReady:
		return phone.Done
	case sectionWorking:
		return phone.Working
	}
	if e.Status == ctrlCelebrating {
		return phone.Done
	}
	return phone.NoBadge
}

// answer runs send and keeps the row in place, saying text, until the host has taken the answer. One the host refuses leaves the request, which asks again.
func (c *controlPhone) answer(e controlEmployee, text string, send func()) {
	if !c.online() {
		return
	}
	if _, ok := c.held.GetUntracked()[e.ID]; ok {
		return
	}
	need := controlNeedOf(e)
	hold := heldAnswer{Emp: e, Need: need, Text: text, At: time.Now()}
	c.setHeld(func(m map[string]heldAnswer) { m[e.ID] = hold })
	c.cx.PlayHaptic(core.HapticLight)
	c.cx.Announce(text)
	send()
	var settle func()
	// Armed under the page itself: a timer armed by a row's handler, or by another timer, would stop with it.
	after := func(d time.Duration) { c.cx.Run(func() { c.cx.AfterFunc(d, settle) }) }
	settle = func() {
		waiting := false
		for _, live := range core.Untracked(c.cx, c.roster) {
			waiting = waiting || live.ID == e.ID && controlNeedOf(live).ID == need.ID
		}
		if waiting && time.Since(hold.At) < answerWait {
			after(answerShown / 3)
			return
		}
		if waiting {
			c.cx.PlayHaptic(core.HapticWarning)
		}
		c.setHeld(func(m map[string]heldAnswer) { delete(m, e.ID) })
	}
	after(answerShown)
}

func (c *controlPhone) setHeld(change func(map[string]heldAnswer)) {
	next := map[string]heldAnswer{}
	for k, v := range c.held.GetUntracked() {
		next[k] = v
	}
	change(next)
	c.held.Set(next)
}

// steady reports whether id's row has been where it is for long enough that a tap on it is meant for it.
func (c *controlPhone) steady(id string) bool { return time.Since(c.moved[id]) >= tapGuard }

// row is an employee in the list, with the answer to what they wait for under their name.
func (c *controlPhone) row(cx *core.Scope, id string, roomy func() bool) core.Node {
	colors := c.colors
	var kept controlEmployee
	item := func() controlEmployee {
		// A row on its way out draws the employee it had.
		if e, ok := c.byID()[id]; ok {
			kept = e
		}
		return kept
	}
	need := core.NewMemoFunc(cx, func() controlNeed { return controlNeedOf(item()) }, func(a, b controlNeed) bool { return reflect.DeepEqual(a, b) }).Get
	resume := func() bool { e := item(); return need().Kind == needNothing && e.resumable() }
	row := phone.Row{
		TestID: "studio-ctrl-emp-" + id,
		LabelFunc: func() string {
			e := item()
			return e.Name + ", " + c.statusText(cx, e)
		},
		Avatar: phone.Avatar{Name: func() string { return item().Name }, Badge: func() phone.Badge { return c.badge(item()) }},
		Title:  func() string { return item().Name },
		Place:  func() string { return c.department(item()) },
		Detail: func() string { return c.detail(cx, item()) },
		DetailTint: func() core.Color {
			switch need().Kind {
			case needQuestion, needPlan:
				return colors.Text()
			}
			if controlSectionOf(item()) == sectionIdle {
				return colors.Faint()
			}
			return colors.Muted()
		},
		DetailLines: func() int {
			switch need().Kind {
			case needQuestion, needPlan:
				return 3
			case needNothing:
				return 1
			}
			return 2
		},
		Quiet: func() bool { return controlSectionOf(item()) == sectionIdle },
		Roomy: roomy,
		Action: &phone.RowAction{TestID: "studio-ctrl-row-resume-" + id, Shown: resume, Text: func() string { return locales.BotsResume(cx) }, Disabled: func() bool { return !c.online() || c.deps.game.Busy.Get() }, OnPress: func() {
			if c.steady(id) {
				c.control(item(), "resume")
			}
		}},
		OnPress: func() { c.openStaff(item()) },
		Below: core.Dynamic(func(cx *core.Scope) core.Node {
			n := need()
			switch n.Kind {
			case needNothing, needLook:
				return core.Group{}
			}
			return core.View{Style: core.Style{Padding: core.Edges{Bottom: 13}}, Children: []core.Node{c.request(cx, item, n)}}
		}),
	}
	// A memo, as what the action reads builds it again: news of the row must not take it from under the finger.
	working := core.NewMemo(cx, func() bool { return controlSectionOf(item()) == sectionWorking }).Get
	return ui.SwipeActions{
		Child: row, NoContextMenu: true, Disabled: func() bool { return !working() || !c.online() }, FullSwipeDisabled: true, ContentStyleFunc: theme.Filled(colors.Background),
		TrailingFunc: func() []ui.SwipeAction {
			if !working() {
				return nil
			}
			return []ui.SwipeAction{{Name: "stop", LabelFunc: func() string { return locales.AgentStop(cx) }, Icon: lucide.Square, Variant: ui.SwipeActionDanger, OnPress: func() { c.stop(item()) }}}
		},
	}
}

// statusText names e's status for assistive technology, which cannot see the badge.
func (c *controlPhone) statusText(cx *core.Scope, e controlEmployee) string {
	if h, ok := c.held.Get()[e.ID]; ok {
		return h.Text
	}
	return c.sectionTitle(cx, controlSectionOf(e))
}

// detail is the line under e's name: what they ask, why they failed, what they work on, or who they are.
func (c *controlPhone) detail(cx *core.Scope, e controlEmployee) string {
	n := controlNeedOf(e)
	if n.Kind == needAccept {
		return e.TaskLabel
	}
	if t := n.Title(); t != "" {
		return t
	}
	switch controlSectionOf(e) {
	case sectionIdle:
		return nonEmptyStr(e.Role, e.TaskLabel)
	case sectionWorking:
		return nonEmptyStr(e.TaskLabel, e.Role)
	}
	return nonEmptyStr(controlWaitText(cx, e.WaitReason), e.TaskLabel, e.Role)
}

func (c *controlPhone) openStaff(e controlEmployee) {
	c.moveLevel.Set(e.Level)
	c.moveRoom.Set(e.Room)
	if e.ID != c.app.Shell.StaffID.GetUntracked() {
		c.commandText.Set("")
	}
	c.app.Shell.StaffID.Set(e.ID)
}

func (c *controlPhone) control(e controlEmployee, action string) {
	it := c.deps.find(e.MissionID)
	if it.ID == "" || !c.online() {
		return
	}
	check := ""
	if action == "recheck" {
		check = e.MissionCheck
	}
	c.cx.PlayHaptic(core.HapticLight)
	c.deps.game.Control(it, action, check)
}

func (c *controlPhone) stop(e controlEmployee) {
	if !c.online() {
		return
	}
	if e.AgentID != "" {
		c.cx.PlayHaptic(core.HapticLight)
		c.app.Bots.StopAgent(e.AgentID)
		return
	}
	c.control(e, "stop")
}

func (c *controlPhone) allow(cx *core.Scope, e controlEmployee, n controlNeed, dec protocol.PermissionDecision) {
	text := locales.PhoneAllowedOnce(cx)
	switch dec {
	case protocol.PermissionDeny:
		text = locales.PhoneDenied(cx)
	case protocol.PermissionAllowAlways:
		text = locales.PermissionAllowAlways(cx)
	}
	c.answer(e, text, func() { c.app.ResolvePermission(e.AgentID, n.ID, dec) })
}

// request answers n in e's row. The page of the employee asks the same in full (controlPhone.pageRequest).
func (c *controlPhone) request(cx *core.Scope, item func() controlEmployee, n controlNeed) core.Node {
	id := item().ID
	off := func() bool { return !c.online() }
	do := func(run func(controlEmployee)) func() {
		return func() {
			if c.steady(id) {
				run(item())
			}
		}
	}
	open := do(c.openStaff)
	button := func(name string, kind phone.Kind, text func(*core.Scope) string, press func()) core.Node {
		return phone.Button{TestID: "studio-ctrl-" + name + "-" + id, Kind: kind, Grow: true, Text: func() string { return text(cx) }, Disabled: off, OnPress: press}
	}
	var body, answers core.Node = core.Group{}, nil
	switch n.Kind {
	case needPermission:
		text, mono := n.Text()
		long := core.NewSignal(cx, text != "")
		if text != "" {
			style := phone.TypeBody
			if mono {
				style = phone.TypeMono
			}
			tint := func() core.Color {
				if _, ok := c.held.Get()[id]; ok {
					return c.colors.Faint()
				}
				return c.colors.Text()
			}
			full := phone.Label(func() string { return text }, style, tint, 0)
			// The unseen copy has every line, so a command whose end does not show is never taken for a short one.
			full.OnTextLayout = func(lines []core.TextLine) { long.Set(len(lines) > 3) }
			body = core.View{Style: core.Style{Margin: core.Edges{Top: -8}, Overflow: core.Hidden}, Children: []core.Node{
				phone.Label(func() string { return text }, style, tint, 3),
				core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Opacity: core.Alpha(0)}, AccessibilityElementsHidden: func() bool { return true }, Children: []core.Node{full}},
			}}
		}
		menu := core.NewSignal(cx, false)
		answers = core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			c.sized(button("deny", phone.Secondary, locales.PermissionDeny, do(func(e controlEmployee) { c.allow(cx, e, n, protocol.PermissionDeny) }))),
			c.sized(core.Show{When: long.Get, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "studio-ctrl-review-" + id, Grow: true, Text: func() string { return locales.PhoneReviewCommand(cx) }, OnPress: open}
			}, Else: func(cx *core.Scope) core.Node {
				return button("allow", phone.Primary, locales.PermissionAllowOnce, do(func(e controlEmployee) { c.allow(cx, e, n, protocol.PermissionAllowOnce) }))
			}}),
			ui.Menu{TestID: "studio-ctrl-more-" + id, Open: menu.Get, OnOpenChange: func(v bool, _ base.Reason) { menu.Set(v) }, Align: core.AlignEnd, LabelFunc: func() string { return locales.PhoneMore(cx) },
				Trigger: ui.Button{Variant: ui.ButtonGhost, Style: core.Style{Width: core.Pt(36), Height: core.Pt(phone.Target)}},
				Face:    core.View{Style: core.Style{Width: core.Pt(36), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(lucide.Ellipsis, 20, c.colors.Muted)}},
				Children: []core.Node{
					core.Show{When: func() bool { return !long.Get() }, Then: func(cx *core.Scope) core.Node {
						return ui.MenuItem{TestID: "studio-ctrl-always-" + id, Icon: lucide.ShieldCheck, TextFunc: func() string { return locales.PermissionAllowAlways(cx) }, Disabled: off, OnSelect: func() { c.allow(cx, item(), n, protocol.PermissionAllowAlways) }}
					}},
					ui.MenuItem{TestID: "studio-ctrl-chat-" + id, Icon: lucide.MessageCircle, TextFunc: func() string { return locales.StudioControlOpenChat(cx) }, OnSelect: func() { c.app.OpenAgent(item().AgentID) }},
				}},
		}}
	case needQuestion:
		var opts []core.Node
		for i, o := range n.Choices() {
			opts = append(opts, phone.Button{TestID: fmt.Sprintf("studio-ctrl-option-%s-%d", id, i), Grow: true, Text: func() string { return o.Label }, Disabled: off, OnPress: do(func(e controlEmployee) {
				c.answer(e, locales.PhoneAnswered(cx), func() {
					c.app.PickQuestionOption(n.Question, 0, o.Label)
					c.app.SubmitQuestion(n.Question)
				})
			})})
		}
		if len(opts) == 0 {
			opts = []core.Node{phone.Button{TestID: "studio-ctrl-reply-" + id, Grow: true, Text: func() string { return locales.HomeReply(cx) }, OnPress: open}}
		}
		answers = phone.Buttons(opts...)
	case needPlan:
		answers = phone.Buttons(
			phone.Button{TestID: "studio-ctrl-open-" + id, Grow: true, Text: func() string { return locales.ShellOpen(cx) }, OnPress: open},
			button("approve", phone.Primary, locales.StudioControlApprovePlan, do(func(e controlEmployee) {
				c.answer(e, locales.PhoneAnswered(cx), func() { c.app.SubmitQuestion(n.Question) })
			})))
	case needAccept:
		answers = phone.Buttons(
			phone.Button{TestID: "studio-ctrl-open-" + id, Grow: true, Text: func() string { return locales.ShellOpen(cx) }, OnPress: do(func(e controlEmployee) { c.openOrder(e.MissionID) })},
			button("accept", phone.Primary, locales.PhoneAccept, do(func(e controlEmployee) { c.accept(cx, e) })))
	default:
		return core.Group{}
	}
	return core.View{Children: []core.Node{body, core.View{Style: core.Style{Margin: core.Edges{Top: 9}}, StyleFunc: func() core.Style {
		if n.Kind == needPermission {
			return core.Style{}
		}
		return core.Style{Margin: core.Edges{Top: 1}}
	}, Children: []core.Node{c.answered(cx, id, answers)}}}}
}

// sized gives a child of a row of answers the same width as its neighbour, or on the narrowest phones a share by its label, so that neither wraps.
func (c *controlPhone) sized(n core.Node) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
		if c.cx.Env().Window().Width < 360 {
			return core.Style{}
		}
		return core.Style{FlexBasis: core.Pt(0)}
	}, Children: []core.Node{n}}
}

// answered shows the answers, or in their place and height the one id was given.
func (c *controlPhone) answered(cx *core.Scope, id string, answers core.Node) core.Node {
	given := core.NewMemo(cx, func() string { return c.held.Get()[id].Text }).Get
	return core.Show{When: func() bool { return given() != "" }, Then: func(*core.Scope) core.Node {
		return core.View{TestID: "studio-ctrl-answered-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target)}, Children: []core.Node{
			theme.Icon(lucide.Check, 18, c.colors.Up), phone.Label(given, phone.TypeBody, c.colors.Muted, 1),
		}}
	}, Else: func(*core.Scope) core.Node { return answers }}
}

func (c *controlPhone) accept(cx *core.Scope, e controlEmployee) {
	if it := c.deps.find(e.MissionID); it.ID != "" {
		c.answer(e, locales.StudioAccepted(cx), func() { c.deps.game.Accept(it) })
	}
}
