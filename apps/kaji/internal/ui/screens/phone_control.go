package screens

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlQueued filters the conversations with a message that has not left the phone, whatever else they are.
const controlQueued state.ControlFilter = "queued"

const (
	// controlQuiet is how many rows a page has at most to leave out the filters and give each row more lines.
	controlQuiet = 8
	// controlLift is how long after the finger is up the list may move: the press it made is still on its way.
	controlLift = 120 * time.Millisecond
	// controlTurn is how long after a page came or went choosing the tab still belongs to that, and does not scroll.
	controlTurn = 300 * time.Millisecond
	// controlSlide is how long the next card takes to come in.
	controlSlide = 240 * time.Millisecond
)

// PhoneStudio is the active host's company for the phone's pages: its roster, its missions and what is being written to them. The shell makes one for each host and keeps it while pages come and go.
type PhoneStudio struct {
	control *controlPhone
	orders  ordersPage
}

// NewPhoneStudio reads the active host's company for the lifetime of cx.
func NewPhoneStudio(cx *core.Scope, app *state.AppState) *PhoneStudio {
	s := &PhoneStudio{}
	studioGame(cx, app, s, nil)
	return s
}

// PhoneControl is the Control tab: what waits for a decision as cards, and everything that works for the user as conversations under them.
func PhoneControl(cx *core.Scope, app *state.AppState, _ *PhoneStudio) core.Node {
	return phone.TabPage(cx, func(cx *core.Scope) core.Node { return newControlPage(cx, app).render(cx) })
}

// controlView is what the page lists, from the top.
type controlView struct {
	// Chips are the filters to choose from and Near whom to write to. Neither shows while it is empty.
	Chips []state.ControlFilter
	Near  []phone.StripItem
	// Away says that the host does not answer, which puts a bar over the list.
	Away bool
	// Deck is the queue of decisions, of which the card with the key Front shows, or every one while Stacked.
	Deck    []state.ControlRequest
	Front   string
	Stacked bool
	// Pressure is how many lines the notice has that the host runs short of something, 0 without one. It stands between what needs an answer and what works.
	Pressure int
	// Tasks are the new conversations whose workspace is still being made, or could not be.
	Tasks []state.HomeDispatch
	Rows  []state.ControlRow
}

// controlAsk is what the user asked the page for. The list is built anew when it changes, wherever the page is scrolled to.
type controlAsk struct {
	Filter    state.ControlFilter
	Searching bool
	Query     string
}

// controlPage is the mounted Control tab.
type controlPage struct {
	cx     *core.Scope
	app    *state.AppState
	colors phone.Colors
	// clock moves the times on from one day to the next.
	clock     *core.Signal[time.Time]
	query     *core.Signal[string]
	searching *core.Signal[bool]
	// unsentOnly has the page show controlQueued, which ControlState does not know.
	unsentOnly *core.Signal[bool]
	view       func() controlView

	scroll *core.Ref
	last   controlView
	asked  controlAsk
	built  bool
	// touched is true while a finger is down and scrolled while the page is away from its top. The list keeps its order for both, and held says that it did. sort has it put in order again.
	touched, dragging, scrolled, held bool
	sort                              *core.Signal[int]
	stopLift                          func() bool
	// dealt is true once a card has shown, whose place the next one takes.
	dealt bool
	// moved is when the row with the key came to where it is, and shift how many times the card with the key has moved since it came.
	moved map[string]time.Time
	shift map[string]int

	swipes *ui.SwipeActionsGroup
	// later is the workspace whose menu of times to come back is open, and task the dispatch whose actions are.
	later, task *core.Signal[string]
	// retrying are the sessions whose last message is on its way to them again.
	retrying *core.Signal[map[string]bool]
	// followed are the sessions whose timeline the page has asked for.
	followed map[string]bool
}

func newControlPage(cx *core.Scope, app *state.AppState) *controlPage {
	c := &controlPage{
		cx: cx, app: app, colors: phone.ColorsOf(cx), clock: usageview.MinuteClock(cx),
		query: core.NewSignal(cx, ""), searching: core.NewSignal(cx, false), unsentOnly: core.NewSignal(cx, false), sort: core.NewSignal(cx, 0),
		later: core.NewSignal(cx, ""), task: core.NewSignal(cx, ""), retrying: core.NewSignalFunc(cx, map[string]bool{}, nil),
		scroll: &core.Ref{}, moved: map[string]time.Time{}, shift: map[string]int{}, swipes: ui.NewSwipeActionsGroup(), followed: map[string]bool{},
	}
	c.view = core.NewMemoFunc(cx, c.build, nil).Get
	c.followTurns()
	c.watchTab()
	return c
}

// wanted is the list as it would be if nobody touched it (tracked).
func (c *controlPage) wanted() controlView {
	ctl := c.app.Control
	if c.searching.Get() {
		return controlView{Away: !phone.Online(c.app), Rows: c.matches()}
	}
	filter, counts := c.filter(), c.counts()
	v := controlView{Away: !phone.Online(c.app), Stacked: filter == state.ControlWaiting}
	if filter == controlQueued {
		v.Rows = c.queued()
	} else {
		v.Rows = ctl.Threads()
	}
	if filter == state.ControlAll || v.Stacked {
		v.Deck = ctl.Deck.Get()
		if p := c.app.Resources.Notice(); p != nil {
			v.Pressure = 1 + len(p.Heaviest)
		}
	}
	if filter == state.ControlAll {
		v.Tasks = c.app.Home.Dispatches()
	}
	busy := counts[state.ControlWaiting]+counts[state.ControlFailed]+counts[controlQueued] > 0 || counts[state.ControlAll] > controlQuiet
	if busy || filter != state.ControlAll || counts[state.ControlSnoozed] > 0 {
		for _, f := range slices.Insert(slices.Clone(state.ControlFilters), 2, controlQueued) {
			if f == state.ControlAll || f == filter || counts[f] > 0 {
				v.Chips = append(v.Chips, f)
			}
		}
	}
	if !busy && filter == state.ControlAll && len(v.Deck) == 0 && !v.Away {
		v.Near = c.near()
	}
	return v
}

// filter is the chosen filter. As the others do, the one of what is still to be sent gives way to the whole list once it leaves nothing.
func (c *controlPage) filter() state.ControlFilter {
	if f := c.app.Control.Filter.Get(); f != state.ControlAll || !c.unsentOnly.Get() || len(c.queued()) == 0 {
		return f
	}
	return controlQueued
}

// queued are the rows with a message that has not left the phone.
func (c *controlPage) queued() []state.ControlRow {
	return slices.DeleteFunc(slices.Clone(c.app.Control.Rows.Get()), func(r state.ControlRow) bool { return c.unsent(r) == "" })
}

// counts is how many rows each filter leaves. Nothing is known to run on hosts that do not answer.
func (c *controlPage) counts() map[state.ControlFilter]int {
	counts := c.app.Control.Counts()
	counts[controlQueued] = len(c.queued())
	if !slices.ContainsFunc(c.app.Control.Rows.Get(), func(r state.ControlRow) bool { return r.Kind == state.AttentionWorking && c.answers(r) }) {
		delete(counts, state.ControlRunning)
	}
	return counts
}

// build is the list to show: what is wanted, held where a finger is on it or it is being read further down.
func (c *controlPage) build() controlView {
	c.sort.Get()
	next := c.wanted()
	ask := controlAsk{Filter: c.filter(), Searching: c.searching.Get(), Query: c.query.Get()}
	at := c.app.Control.DeckAt.Get()
	fresh := !c.built || ask != c.asked
	c.held = !fresh && (c.touched || c.scrolled)
	switch {
	case !fresh && c.touched:
		next = c.last.frozen(c.app.Control.Rows.Get(), c.app.Home.Dispatches())
	case !fresh && c.scrolled:
		next.Rows = state.HoldControl(c.last.Rows, next.Rows)
	}
	next.Front = controlFront(c.last, next.Deck, at)
	if fresh {
		c.dealt = false
	} else {
		now := c.cx.Now()
		for _, key := range controlMoved(c.last, next) {
			c.moved[key] = now
		}
		if next.Stacked {
			for i, r := range next.Deck {
				if i >= len(c.last.Deck) || c.last.Deck[i].Key != r.Key {
					c.shift[r.Key]++
				}
			}
		}
	}
	c.last, c.asked, c.built = next, ask, true
	return next
}

var (
	controlByKeyPool = sync.Pool{
		New: func() any {
			return make(map[string]int, 128)
		},
	}
	controlInDeckPool = sync.Pool{
		New: func() any {
			return make(map[string]struct{}, 64)
		},
	}
)

// frozen is v with every row and card where it is, each saying what it says now. One that has left keeps its last words.
func (v controlView) frozen(rows []state.ControlRow, tasks []state.HomeDispatch) controlView {
	if len(v.Rows) > 0 {
		outRows := make([]state.ControlRow, len(v.Rows))
		if len(rows) > 0 {
			byKey := controlByKeyPool.Get().(map[string]int)
			// Iterate backwards so the earliest occurrence wins in a single map write per row.
			for j := len(rows) - 1; j >= 0; j-- {
				byKey[rows[j].Key] = j
			}
			for i := range v.Rows {
				if j, ok := byKey[v.Rows[i].Key]; ok {
					outRows[i] = rows[j]
				} else {
					outRows[i] = v.Rows[i]
				}
			}
			clear(byKey)
			controlByKeyPool.Put(byKey)
		} else {
			copy(outRows, v.Rows)
		}
		v.Rows = outRows
	}
	if len(v.Tasks) > 0 {
		outTasks := make([]state.HomeDispatch, len(v.Tasks))
		if len(tasks) > 0 {
			byKey := controlByKeyPool.Get().(map[string]int)
			for j := len(tasks) - 1; j >= 0; j-- {
				byKey[tasks[j].Key] = j
			}
			for i := range v.Tasks {
				if j, ok := byKey[v.Tasks[i].Key]; ok {
					outTasks[i] = tasks[j]
				} else {
					outTasks[i] = v.Tasks[i]
				}
			}
			clear(byKey)
			controlByKeyPool.Put(byKey)
		} else {
			copy(outTasks, v.Tasks)
		}
		v.Tasks = outTasks
	}
	return v
}

// controlFront is the key of the card in front: the one the user went to, else the one that is there, else the one that stood behind it, else the oldest.
func controlFront(last controlView, deck []state.ControlRequest, at string) string {
	if len(deck) == 0 {
		return ""
	}
	inDeck := controlInDeckPool.Get().(map[string]struct{})
	defer func() {
		clear(inDeck)
		controlInDeckPool.Put(inDeck)
	}()
	for i := range deck {
		inDeck[deck[i].Key] = struct{}{}
	}
	if _, ok := inDeck[at]; ok {
		return at
	}
	if _, ok := inDeck[last.Front]; ok {
		return last.Front
	}
	was := -1
	for i := range last.Deck {
		if last.Deck[i].Key == last.Front {
			was = i
			break
		}
	}
	for i := was + 1; i < len(last.Deck); i++ {
		if _, ok := inDeck[last.Deck[i].Key]; ok {
			return last.Deck[i].Key
		}
	}
	return deck[0].Key
}

// cards are the requests that show.
func (v controlView) cards() []state.ControlRequest {
	if v.Stacked {
		return v.Deck
	}
	i := slices.IndexFunc(v.Deck, func(r state.ControlRequest) bool { return r.Key == v.Front })
	if i < 0 {
		return nil
	}
	return v.Deck[i : i+1]
}

// cardKey names a card and where it stands: one that has moved is mounted anew, so that it ignores the tap meant for what was there, as a card that has just come does.
func (c *controlPage) cardKey(r state.ControlRequest) string {
	return r.Key + "#" + strconv.Itoa(c.shift[r.Key])
}

// controlMoved are the keys of the rows that stand elsewhere in next than in last.
func controlMoved(last, next controlView) []string {
	above := func(v controlView) (keys []string) {
		for _, r := range v.cards() {
			keys = append(keys, r.Key)
		}
		for _, t := range v.Tasks {
			keys = append(keys, t.Key)
		}
		return keys
	}
	all := last.Away != next.Away || (len(last.Chips) > 0) != (len(next.Chips) > 0) || (len(last.Near) > 0) != (len(next.Near) > 0) || last.Pressure != next.Pressure || !slices.Equal(above(last), above(next))
	var out []string
	for i, r := range next.Rows {
		if all || i >= len(last.Rows) || last.Rows[i].Key != r.Key {
			out = append(out, r.Key)
		}
	}
	for _, t := range next.Tasks {
		if all {
			out = append(out, t.Key)
		}
	}
	return out
}

// steady is press for the row with key, once it has been where it is for long enough that the tap was meant for it.
func (c *controlPage) steady(key string, press func()) func() {
	return func() {
		if c.cx.Now().Sub(c.moved[key]) >= state.CardGuard {
			press()
		}
	}
}

// down holds the list from the moment a finger is on it.
func (c *controlPage) down() {
	if c.stopLift != nil {
		c.stopLift()
		c.stopLift = nil
	}
	c.touched = true
}

// up lets the list move again, a moment later.
func (c *controlPage) up() {
	if c.stopLift != nil || c.dragging || !c.touched {
		return
	}
	// Under the page: a timer armed by the handler of a row would stop with the row.
	c.cx.Run(func() {
		c.stopLift = c.cx.AfterFunc(controlLift, func() { c.stopLift, c.touched = nil, false; c.release() })
	})
}

// release puts a list that was held in order, once nothing holds it.
func (c *controlPage) release() {
	if c.held && !c.touched {
		c.sort.Update(func(n int) int { return n + 1 })
	}
}

func (c *controlPage) onTouch(e core.TouchEvent) {
	switch e.Phase {
	case core.TouchStart:
		c.down()
	case core.TouchEnd, core.TouchCancel:
		c.up()
	}
}

// watchTab scrolls to the top when the tab is chosen while it shows.
func (c *controlPage) watchTab() {
	sh := c.app.Shell
	var tab state.MobileTab
	var top state.PhoneRoute
	var turned time.Time
	c.cx.Effect(func() {
		t, r, now := sh.MobileTab(), sh.PhoneTop(), c.cx.Now()
		if t != tab || !r.Same(top) {
			tab, top, turned = t, r, now
			return
		}
		if t == state.MobileTabControl && r.Page == "" && now.Sub(turned) > controlTurn {
			c.cx.Untrack(func() { c.scroll.ScrollTo(core.Point{}, !ui.ReduceMotion(c.cx)) })
		}
	})
}

func (c *controlPage) search(open bool) {
	c.cx.Batch(func() {
		c.query.Set("")
		c.searching.Set(open)
	})
}

func (c *controlPage) render(cx *core.Scope) core.Node {
	phone.InPage(cx, c.searching.Get, func() { c.search(false) })
	order := core.NewMemoFunc(cx, func() []string {
		var keys []string
		for _, r := range c.view().Rows {
			keys = append(keys, r.Key)
		}
		return keys
	}, slices.Equal[[]string]).Get
	mounted := false
	cx.Effect(func() {
		order()
		if mounted && !ui.ReduceMotion(cx) {
			cx.AnimateLayout(core.LayoutAnimation{Update: &core.LayoutTransition{Curve: core.LayoutSpring, Response: 320 * time.Millisecond, DampingRatio: .9}})
		}
		mounted = true
	})
	// What the filter and the search leave is read from its start.
	filter := core.NewMemo(cx, c.filter).Get
	first := true
	cx.Effect(func() {
		filter()
		c.searching.Get()
		c.query.Get()
		if !first {
			cx.Untrack(func() { c.scroll.ScrollTo(core.Point{}, false) })
		}
		first = false
	})
	return core.View{TestID: "control-room-surface", Style: phone.Fill, OnTouchCapture: c.onTouch, Children: []core.Node{
		c.header(cx),
		core.Show{When: c.searching.Get, Then: func(cx *core.Scope) core.Node {
			return phone.FilterField(cx, "control-search-field", c.query.Get, c.query.Set, func() string { return locales.SidebarSearch(cx) }, func() { c.search(false) })
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return len(c.view().Chips) > 0 }, Then: c.chips}
		}},
		c.list(cx),
		c.laterMenu(cx),
		c.taskSheet(cx),
	}}
}

func (c *controlPage) header(cx *core.Scope) core.Node {
	return phone.TabHeader(cx, c.app, func() string { return locales.TabControl(cx) },
		phone.IconButton{TestID: "control-search", Icon: lucide.Search, Label: func() string { return locales.SidebarSearch(cx) }, Tint: c.colors.Text, OnPress: func() { c.search(!c.searching.GetUntracked()) }},
		c.bell(cx))
}

// bell opens what notifies the user. While this device does not, the bell is crossed out and says so.
func (c *controlPage) bell(cx *core.Scope) core.Node {
	notify, _ := phone.WatchNotifying(cx, c.app)
	return phone.IconButton{TestID: "control-notifications", Icon: func() *core.SVG {
		if notify().Silent() {
			return lucide.BellOff()
		}
		return lucide.Bell()
	}, Label: func() string {
		if notify().Silent() {
			return phone.Spoken(locales.SettingsNotifications(cx), locales.PhNotifyOffDetail(cx))
		}
		return locales.SettingsNotifications(cx)
	}, Tint: func() core.Color {
		if notify().Silent() {
			return c.colors.Waiting()
		}
		return c.colors.Text()
	}, OnPress: func() { c.app.Shell.OpenPhoneDetail(state.PhoneNotifications, "") }}
}

func (c *controlPage) chips(cx *core.Scope) core.Node {
	names := map[state.ControlFilter]func(*core.Scope) string{
		controlQueued: locales.PhControlQueued, state.ControlAll: locales.PhControlAll, state.ControlWaiting: locales.PhControlWaiting, state.ControlRunning: locales.PhControlRunning,
		state.ControlNew: locales.PhControlNew, state.ControlFailed: locales.PhControlFailed, state.ControlSnoozed: locales.PhControlSnoozed,
	}
	return phone.Chips(cx, "control-chips", func() []phone.Chip {
		counts := c.counts()
		var out []phone.Chip
		for _, f := range c.view().Chips {
			out = append(out, phone.Chip{ID: cmp.Or(string(f), "all"), Text: names[f](cx), Count: counts[f], Waits: f == state.ControlWaiting})
		}
		return out
	}, func() string { return cmp.Or(string(c.filter()), "all") }, func(id string) {
		f := state.ControlFilter(strings.TrimPrefix(id, "all"))
		cx.Batch(func() {
			c.unsentOnly.Set(f == controlQueued)
			if f == controlQueued {
				f = state.ControlAll
			}
			c.app.Control.Filter.Set(f)
		})
	})
}

func (c *controlPage) list(cx *core.Scope) core.Node {
	app := c.app
	refreshing := core.NewSignal(cx, false)
	cx.Effect(func() { app.ActiveHostID.Get(); cx.Untrack(func() { refreshing.Set(false) }) })
	nothing := core.NewMemo(cx, func() bool {
		v := c.view()
		return len(v.Rows)+len(v.Tasks)+len(v.Deck) == 0
	}).Get
	page := phone.Column("control-list",
		// Anchored content stays where it is when something comes above it. At the top that is this line, so that a card which comes there shows. A Scroll should not anchor while it rests at the top: https://github.com/nsgo-dev/nsgo/issues/5468
		core.View{Style: core.Style{Height: core.Pt(1)}},
		core.Show{When: func() bool { return len(c.view().Near) > 0 }, Then: c.strip},
		core.EachFunc(func() []state.ControlRequest { return c.view().cards() }, c.cardKey, equalControlRequest, c.card),
		core.Show{When: func() bool { return c.view().Pressure > 0 }, Then: func(cx *core.Scope) core.Node { return hostview.PhonePressure(cx, app) }},
		core.EachFunc(func() []state.HomeDispatch { return c.view().Tasks }, func(t state.HomeDispatch) string { return t.Key }, equalHomeDispatch, c.taskRow),
		core.View{TestID: "control-threads", Children: []core.Node{
			core.EachFunc(func() []state.ControlRow { return c.view().Rows }, func(r state.ControlRow) string { return r.Key }, equalControlRow, c.thread),
		}},
		core.Show{When: nothing, Then: c.empty},
	)
	page.Ref = c.scroll
	page.AnchorContent = true
	page.OnScroll = func(e core.ScrollEvent) {
		c.scrolled = e.Offset.Y > 8
		if !c.scrolled {
			c.release()
		}
	}
	page = phone.KeepOffset(cx, page)
	c.scrolled = page.ContentOffset.Y > 8
	page.OnScrollDragStart = func(core.ScrollEvent) { c.dragging = true; c.down(); c.swipes.Close() }
	page.OnScrollDragEnd = func(core.ScrollEvent) { c.dragging = false; c.up() }
	page.Refreshing = refreshing.Get
	page.OnRefresh = func() {
		refreshing.Set(true)
		left := 1
		done := func() {
			if left--; left == 0 {
				refreshing.Set(false)
			}
		}
		if studio := app.Shell.Studio.GetUntracked(); studio != nil {
			left++
			studio.RefreshThen(done)
		}
		app.RefreshAllThen(done)
	}
	return page
}

// empty stands in for a list with nothing in it.
func (c *controlPage) empty(cx *core.Scope) core.Node {
	app := c.app
	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch {
		case c.searching.Get() || c.filter() != state.ControlAll:
			return core.View{TestID: "control-nothing", Style: core.Style{Padding: core.Symmetric(28, phone.Inset), AlignItems: core.AlignCenter}, Children: []core.Node{phone.Label(func() string { return locales.PhControlNothing(cx) }, phone.TypeBody, c.colors.Muted, 0)}}
		case !phone.Online(app):
			return phone.Unreached(cx, app)
		case len(app.Projects.Get()) == 0 && len(app.Providers.Get()) > 0:
			// Without a project there is nowhere to start anything.
			return core.View{TestID: "control-empty", Style: core.Style{Gap: 8, Padding: core.Edges{Top: 48, Left: 32, Right: 32}, Width: core.Pct(100), MaxWidth: core.Pt(344), AlignSelf: core.AlignCenter}, Children: []core.Node{
				phone.Button{TestID: "welcome-open-project", Kind: phone.Primary, Text: func() string { return locales.ShellAddProject(cx) }, OnPress: func() { app.NewWorkspaceOpen.Set(true) }},
				phone.Button{TestID: "welcome-start-demo", Text: func() string { return locales.HomeTryDemo(cx) }, OnPress: app.CreateDemoWorkspace},
			}}
		}
		return core.Group{}
	})
}

// near is whom to write to while nothing waits: the staff with the least to do, then the sessions, then the others.
func (c *controlPage) near() []phone.StripItem {
	const first = 3 // the staff who stand before the sessions
	app := c.app
	var out []phone.StripItem
	if studio := app.Shell.Studio.Get(); studio != nil {
		busy := map[string]int{}
		for _, r := range app.Control.Rows.Get() {
			if r.Kind == state.AttentionWorking && r.Staff.ID != "" {
				busy[r.Staff.ID]++
			}
		}
		staff := slices.DeleteFunc(slices.Clone(studio.Staff.Get()), func(p protocol.StudioEmployee) bool { return p.OffDuty })
		slices.SortStableFunc(staff, func(a, b protocol.StudioEmployee) int { return cmp.Compare(busy[a.ID], busy[b.ID]) })
		for _, p := range staff {
			out = append(out, phone.StripItem{ID: "staff-" + p.ID, Name: cmp.Or(p.Name, p.ID), Face: phone.Face(p)})
		}
	}
	var sessions []phone.StripItem
	for _, p := range app.Providers.Get() {
		if p.Enabled && p.Status == protocol.ProviderStatusReady {
			sessions = append(sessions, phone.StripItem{ID: "provider-" + p.Provider, Name: cmp.Or(p.Label, p.Provider), Provider: p.Provider, Extends: p.Extends})
		}
	}
	return slices.Insert(out, min(first, len(out)), sessions...)
}

func (c *controlPage) strip(cx *core.Scope) core.Node {
	return phone.Strip{TestID: "control-strip", Items: func() []phone.StripItem { return c.view().Near }, OnPress: func(id string) {
		to := state.ComposeTarget{}
		if staff, ok := strings.CutPrefix(id, "staff-"); ok {
			to.Staff = staff
		} else {
			to.Provider = strings.TrimPrefix(id, "provider-")
		}
		c.app.Shell.OpenCompose(to)
	}}
}

// laterMenu asks when the workspace of a swiped row comes back. It belongs to the page, as the row may leave while it is open.
func (c *controlPage) laterMenu(cx *core.Scope) core.Node {
	return motion.Menu{TestID: "control-later", Open: func() bool { return c.later.Get() != "" }, OnOpenChange: func(open bool, _ base.Reason) {
		if !open {
			c.later.Set("")
		}
	}, LabelFunc: func() string { return locales.PhControlLater(cx) }, Face: core.View{}, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
		id := c.later.Get()
		if id == "" {
			return core.Group{}
		}
		return shellkit.SnoozeItems(cx, c.app, func() protocol.Workspace { return c.workspace(id) }, nil, func() { c.later.Set("") })
	})}}
}

func (c *controlPage) workspace(id string) protocol.Workspace {
	all := c.app.Workspaces.Get()
	if i := slices.IndexFunc(all, func(w protocol.Workspace) bool { return w.ID == id }); i >= 0 {
		return all[i]
	}
	return protocol.Workspace{ID: id}
}
