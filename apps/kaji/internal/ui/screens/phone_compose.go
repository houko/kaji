package screens

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// workRecents is how many of the last recipients Compose remembers and shows first.
	workRecents = 6
	workAuto    = "auto"
	workAll     = "everyone"
)

// workTo is who new work goes to: a provider's session, someone of the company, a department, the least busy department (workAuto) or everyone (workAll). Its Key names it in test ids and among the recents.
type workTo struct {
	Key      string
	Provider string
	Staff    string
	Room     string
	Level    int
}

func workAgent(provider string) workTo { return workTo{Key: "session-" + provider, Provider: provider} }

func workRoom(room string, level int) workTo {
	return workTo{Key: fmt.Sprintf("room-%d-%s", level+1, room), Room: room, Level: level}
}

// order reports whether the work becomes a mission of the company.
func (t workTo) order() bool { return t.Provider == "" && t.Key != "" && t.Key != workAll }

// workCompose is the page that starts work, whoever does it. A session's task is Home's dispatch, with its draft for each project; a mission is the office's own order form; what goes to everyone has a text of its own.
type workCompose struct {
	app  *state.AppState
	form orderForm
	desk *controlPhone

	to      *core.Signal[workTo]
	recents *core.Persisted[[]string]
	// lined is the order of the recipients, which stays while the page is open.
	lined *core.Signal[[]string]
	all   *core.Signal[string]
	// filled is the verification command the page put in itself, from the project's last mission.
	filled string
	// found is the sessions' draft as the page came upon it, which nobody has typed into since.
	found string

	finding, projects, branches, checking, options *core.Signal[bool]
	text                                           *core.Ref
	// whole waits for the word the keyboard composes before the text goes.
	whole phone.WholeDraft
}

// PhoneCompose is what the compose key opens over any page (ShellUIState.ComposeOpen), for the person, session or project ShellUIState.ComposeTo names. It keeps its text until the host has taken it.
func PhoneCompose(cx *core.Scope, app *state.AppState, s *PhoneStudio) core.Node {
	sh, h := app.Shell, app.Home
	closed := func() *core.Signal[bool] { return core.NewSignal(cx, false) }
	w := &workCompose{
		app: app, form: s.orders.form, desk: s.control,
		to: core.NewSignal(cx, workTo{}), recents: core.NewPersisted(cx, "kaji.phone.recipients."+app.ActiveHostID.GetUntracked(), []string(nil), core.PersistOptions{}),
		lined: core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]), all: core.NewSignal(cx, ""),
		finding: closed(), projects: closed(), branches: closed(), checking: closed(), options: closed(), text: &core.Ref{},
	}
	// What the host does not take of a text for everyone goes back into the page.
	w.desk.broadcastEnded = func(text string, taken bool) {
		switch kept := w.all.GetUntracked(); {
		case !taken && kept == "":
			w.all.Set(text)
		case taken && kept == text:
			w.all.Set("")
		}
	}
	// A task taken back from Home, and a shortcut, ask for the sessions' side by raising FocusDispatch.
	cx.Effect(func() {
		if h.FocusDispatch.Get() {
			cx.Untrack(func() {
				h.FocusDispatch.Set(false)
				if !sh.ComposeOpen.Get() {
					sh.OpenCompose(state.ComposeTarget{Provider: h.Config.Get().Provider})
				} else if w.to.Get().Provider == "" {
					w.choose(cx, workAgent(h.Config.Get().Provider))
				}
				cx.Post(w.text.Focus)
			})
		}
	})
	// A mission that goes on, and a new one of the orders page, open the page with the form as it is, and the host's answer to an order closes it.
	cx.Effect(func() {
		on := w.form.ordering.Get()
		cx.Untrack(func() {
			if open := sh.ComposeOpen.Get(); on != open && (on || w.to.Get().order()) {
				sh.ComposeOpen.Set(on)
			}
		})
	})
	cx.Effect(func() {
		open, target := sh.ComposeOpen.Get(), sh.ComposeTo.Get()
		cx.Untrack(func() {
			if open {
				w.lined.Set(nil)
				w.found = h.Draft()
				w.begin(cx, target)
				return
			}
			w.form.ordering.Set(false)
			w.unfill()
			for _, part := range []*core.Signal[bool]{w.finding, w.projects, w.branches, w.checking, w.options} {
				part.Set(false)
			}
			sh.ComposeTo.Set(state.ComposeTarget{})
			sh.ComposeDictate.Set(false)
		})
	})
	// The page may open before the host has said who there is. Who comes later joins the line, and is chosen if the page waits for them.
	cx.Effect(func() {
		if !sh.ComposeOpen.Get() {
			return
		}
		w.sessions()
		w.people()
		h.Config.Get()
		cx.Untrack(func() {
			if w.to.Get().Key == "" {
				typed := h.Draft()
				w.begin(cx, sh.ComposeTo.Get())
				// What was typed for nobody yet goes to who is chosen now. What waited here for a session stays.
				if to := w.to.Get(); typed != w.found && to.Key != "" && to.Provider == "" {
					waiting := w.read(to)
					w.write(to, typed)
					w.write(workTo{}, waiting)
				}
			} else {
				w.line()
			}
		})
	})
	// Home keeps a draft per project. One typed before the host has named its projects comes along to the first that shows.
	placed := core.Untracked(cx, h.Project) != nil
	cx.Effect(func() {
		on := h.Project() != nil
		cx.Untrack(func() {
			if on && !placed && sh.ComposeOpen.Get() {
				if !h.HasUnassigned() {
					w.found = h.Draft()
				}
				h.CarryUnassigned()
			}
			placed = on
		})
	})
	// The session starts with Home's settings, so its provider is always the ringed one: a provider picked in the options takes the ring along, and new defaults of the host give way to it.
	cx.Effect(func() {
		provider := h.Config.Get().Provider
		cx.Untrack(func() {
			to := w.to.Get()
			switch {
			case !sh.ComposeOpen.Get() || to.Provider == "" || provider == "" || provider == to.Provider:
			case !h.ConfigChosen() && slices.Contains(w.sessions(), to):
				h.SetProvider(to.Provider)
			default:
				w.to.Set(workAgent(provider))
			}
		})
	})
	cx.Cleanup(w.close)
	return core.Show{When: sh.ComposeOpen.Get, Then: func(cx *core.Scope) core.Node {
		return core.Modal{TestID: "compose", Animation: core.ModalSlide, Presentation: core.ModalFullScreen, LabelFunc: func() string { return locales.PhoneNewConversation(cx) },
			OnRequestClose: func(string) {
				if w.finding.GetUntracked() {
					w.finding.Set(false)
					return
				}
				w.close()
			},
			Style: core.Style{FlexGrow: 1}, StyleFunc: theme.Filled(phone.ColorsOf(cx).Background),
			Children: []core.Node{phone.PushPage(cx, w.page), w.sheets(cx)},
		}
	}}
}

func (w *workCompose) close() { w.app.Shell.ComposeOpen.Set(false) }

// begin fills the page in as it opens: who target names, else who still has a text, else who was written to last.
func (w *workCompose) begin(cx *core.Scope, target state.ComposeTarget) {
	h := w.app.Home
	ordering := w.form.ordering.Get()
	if ordering || target.Staff != "" || target.Provider != "" {
		// What waits for somebody else stays with them.
		w.to.Set(workTo{})
	}
	if target.Project != "" {
		w.setProject(target.Project)
	}
	known := w.everyone()
	find := func(key string) (workTo, bool) {
		i := slices.IndexFunc(known, func(t workTo) bool { return t.Key == key })
		if i < 0 {
			return workTo{}, false
		}
		return known[i], true
	}
	to := w.to.Get()
	switch {
	case ordering && w.form.continuing():
		w.to.Set(workRoom(w.form.room().id, w.form.floor.Get()))
	case ordering:
		w.choose(cx, workRoom(w.form.room().id, w.form.floor.Get()))
	case target.Staff != "":
		if t, ok := find("staff-" + target.Staff); ok {
			w.choose(cx, t)
		}
	case target.Provider != "":
		w.choose(cx, workAgent(target.Provider))
	case to.Key != "" && strings.TrimSpace(w.read(to)) != "":
		w.choose(cx, to)
	default:
		var next workTo
		if p := h.Config.Get().Provider; p != "" {
			next = workAgent(p)
		}
		for _, key := range w.recents.Get() {
			if t, ok := find(key); ok {
				next = t
				break
			}
		}
		if next.Key != "" {
			w.choose(cx, next)
		}
	}
	w.line()
}

// line puts who is not in the line yet after those who are, so that nobody moves under a finger: the chosen one in front, the recent ones, the people with the least busy first, the providers, and everyone last.
func (w *workCompose) line() {
	keys := slices.DeleteFunc(slices.Clone(w.lined.Get()), func(key string) bool { return key == workAll })
	if key := w.to.Get().Key; key != "" && key != workAll && !slices.Contains(keys, key) {
		keys = append([]string{key}, keys...)
	}
	recent := func(t workTo) int {
		if i := slices.Index(w.recents.Get(), t.Key); i >= 0 {
			return i
		}
		return workRecents
	}
	// A department shows once it was written to.
	rooms := slices.DeleteFunc(append(w.departments(), workTo{Key: workAuto}), func(t workTo) bool { return recent(t) == workRecents })
	known := slices.Concat(rooms, w.people(), w.sessions())
	slices.SortStableFunc(known, func(a, b workTo) int { return cmp.Compare(recent(a), recent(b)) })
	for _, t := range known {
		if !slices.Contains(keys, t.Key) {
			keys = append(keys, t.Key)
		}
	}
	w.lined.Set(append(keys, workAll))
}

// sessions are the providers that can start a session (tracked).
func (w *workCompose) sessions() []workTo {
	var out []workTo
	for _, p := range w.app.Providers.Get() {
		if p.Enabled && p.Status != protocol.ProviderStatusUnavailable {
			out = append(out, workAgent(p.Provider))
		}
	}
	return out
}

// people are the company's staff and bots, the least busy first (tracked).
func (w *workCompose) people() []workTo {
	list := slices.DeleteFunc(slices.Clone(w.desk.now()), func(e controlEmployee) bool { return e.Standalone })
	busy := func(e controlEmployee) int {
		switch {
		case e.OffDuty:
			return 3
		case e.Status == ctrlWorking || e.Status == ctrlThinking:
			return 1
		case e.Status == ctrlAttention || e.Status == ctrlError:
			return 2
		}
		return 0
	}
	slices.SortStableFunc(list, func(a, b controlEmployee) int { return cmp.Compare(busy(a), busy(b)) })
	out := make([]workTo, len(list))
	for i, e := range list {
		out[i] = workTo{Key: "staff-" + e.ID, Staff: e.ID}
	}
	return out
}

// departments are the rooms that take orders, on every floor (tracked).
func (w *workCompose) departments() []workTo {
	var out []workTo
	for level := range w.desk.deps.floors() {
		for _, r := range rooms {
			if r.assignable() {
				out = append(out, workRoom(r.id, level))
			}
		}
	}
	return out
}

func (w *workCompose) everyone() []workTo {
	return slices.Concat(w.sessions(), w.people(), []workTo{{Key: workAuto}}, w.departments(), []workTo{{Key: workAll}})
}

func (w *workCompose) name(cx *core.Scope, t workTo) string {
	switch {
	case t.Provider != "":
		if p := w.app.ProviderByID(t.Provider); p != nil {
			return cmp.Or(p.Label, p.Provider)
		}
		return t.Provider
	case t.Staff != "":
		return w.desk.byID()[t.Staff].Name
	case t.Room != "":
		return w.desk.place(t.Room, t.Level)
	case t.Key == workAuto:
		return locales.StudioControlAutoRoom(cx)
	}
	return locales.PhoneEveryone(cx)
}

// workFace is the portrait of e, whom the company employs or whose bot works for it.
func workFace(e controlEmployee) string {
	if e.StaffRecord != nil {
		return phone.Face(*e.StaffRecord)
	}
	return phone.LeadFace(e.Room, e.Name)
}

func (w *workCompose) item(cx *core.Scope, t workTo) phone.StripItem {
	out := phone.StripItem{ID: t.Key, Name: w.name(cx, t)}
	switch {
	case t.Provider != "":
		out.Provider, out.Extends = t.Provider, w.app.ProviderExtends(t.Provider)
	case t.Staff != "":
		out.Face = workFace(w.desk.byID()[t.Staff])
	case t.Room != "":
		out.Icon = studio.StationIcon(w.desk.deps.kind(), t.Room, t.Level)
	case t.Key == workAuto:
		out.Icon = lucide.Sparkles
	default:
		out.Icon = lucide.UsersRound
	}
	return out
}

// workProvider is what runs e, "" while nobody knows (tracked).
func workProvider(app *state.AppState, e controlEmployee) string {
	for _, b := range app.Bots.Bots.Get() {
		if b.ID == e.BotID && b.ID != "" {
			return b.Provider
		}
	}
	return ""
}

// strip are the recipients in line, with the chosen one in front when it is not among them (tracked).
func (w *workCompose) strip(cx *core.Scope) []phone.StripItem {
	known := map[string]workTo{}
	for _, t := range w.everyone() {
		known[t.Key] = t
	}
	to := w.to.Get()
	known[to.Key] = to
	keys := w.lined.Get()
	if to.Key != "" && !slices.Contains(keys, to.Key) {
		keys = append([]string{to.Key}, keys...)
	}
	var out []phone.StripItem
	for _, key := range keys {
		if t, ok := known[key]; ok && (t.Staff == "" || w.desk.byID()[t.Staff].ID != "") {
			out = append(out, w.item(cx, t))
		}
	}
	return out
}

// read is the text for t (tracked).
func (w *workCompose) read(t workTo) string {
	switch {
	case t.order():
		return w.form.brief.get()
	case t.Key == workAll:
		return w.all.Get()
	}
	return w.app.Home.Draft()
}

func (w *workCompose) write(t workTo, text string) {
	switch {
	case t.order():
		w.form.brief.set(text)
	case t.Key == workAll:
		w.all.Set(text)
	default:
		w.app.Home.SetDraft(text)
	}
}

// project is the project the work happens in, "" for none (tracked).
func (w *workCompose) project() string {
	if w.to.Get().order() {
		return w.form.project.Get()
	}
	if p := w.app.Home.Project(); p != nil {
		return p.ID
	}
	return ""
}

// setProject has the work happen in project id. The text on the page comes along unless a draft waits there.
func (w *workCompose) setProject(id string) {
	h, to := w.app.Home, w.to.Get()
	w.desk.project.Set(cmp.Or(id, practiceProject))
	if to.order() {
		w.unfill()
		w.aim(to, id)
		return
	}
	text := h.Draft()
	move := text != "" && len(h.Attachments()) == 0 && !h.Uploading()
	from := h.Project()
	h.SetProject(id)
	if move && h.Draft() == "" {
		h.SetDraft(text)
		if from != nil && from.ID != id {
			h.SetProject(from.ID)
			h.SetDraft("")
			h.SetProject(id)
		}
	}
}

// choose has the work go to t. The text on the page stays, and one that waited for t takes the place it came from.
func (w *workCompose) choose(cx *core.Scope, t workTo) {
	from := w.to.Get()
	typed, project := "", w.project()
	if from.Key != "" {
		typed = w.read(from)
	}
	w.unfill()
	if t.order() {
		if !from.order() || w.form.project.Get() != "" {
			w.desk.project.Set(cmp.Or(project, practiceProject))
		} else {
			project = ""
		}
		w.form.ordering.Set(true)
		w.aim(t, project)
	} else {
		w.to.Set(t)
		w.form.ordering.Set(false)
		if from.order() && project != "" {
			w.app.Home.SetProject(project)
		}
		if t.Provider != "" && t.Provider != w.app.Home.Config.Get().Provider {
			w.app.Home.SetProvider(t.Provider)
		}
	}
	w.to.Set(t)
	// The order form and Home's draft each carry their own text along.
	same := from.order() == t.order() && (from.Key == workAll) == (t.Key == workAll)
	if from.Key != "" && !same && strings.TrimSpace(typed) != "" {
		waiting := w.read(t)
		w.write(t, typed)
		w.write(from, waiting)
	}
	w.fill()
}

// aim points the order form at t in project id.
func (w *workCompose) aim(t workTo, id string) {
	d := w.desk
	room, level, staff := t.Room, t.Level, d.byID()[t.Staff]
	switch {
	case t.Key == workAuto:
		if !d.allFloors.Get() {
			level = d.deps.floorIndex.Get()
		}
		room = pickAutoDispatchRoom(d.roster(), level, id != "")
	case t.Staff != "":
		room, level = staff.Room, staff.Level
		if room == "" || room == "lobby" || room == "lounge" {
			room = "product"
		}
	}
	// The one who is asked leads it, else the department's own lead. The demo team only works in the practice folder.
	real := func(bot string) bool {
		p := workProvider(w.app, controlEmployee{BotID: bot})
		return p != "" && (id == "" || p != "demo")
	}
	lead := "new"
	if id == "" {
		lead = "demo"
	}
	if real(staff.BotID) {
		lead = staff.BotID
	} else if i := slices.IndexFunc(d.roster(), func(e controlEmployee) bool {
		return e.Room == room && e.Level == level && e.Seat == 0 && e.StaffRecord != nil && real(e.BotID)
	}); i >= 0 {
		lead = d.roster()[i].BotID
	}
	w.form.aim(id, room, level, lead)
	w.fill()
}

// fill takes the verification command from the project's last mission that had one.
func (w *workCompose) fill() {
	if !w.to.Get().order() || w.form.continuing() || w.form.check.get() != "" {
		return
	}
	if checks := w.checks(); len(checks) > 0 {
		w.filled = checks[0]
		w.form.check.set(w.filled)
	}
}

// unfill takes back a command the page filled in, which is no draft of the user's.
func (w *workCompose) unfill() {
	if w.filled != "" && w.form.check.get() == w.filled {
		w.form.check.set("")
	}
	w.filled = ""
}

// moved follows the form to another department than the one asked, which then is who the work goes to.
func (w *workCompose) moved() {
	room, level := w.form.room().id, w.form.floor.Get()
	if to := w.to.Get(); to.Staff != "" || to.Room != room || to.Level != level {
		w.to.Set(workRoom(room, level))
	}
	w.fill()
}

// planned goes on with an order saved for later, which the form has taken back.
func (w *workCompose) planned() {
	w.to.Set(workRoom(w.form.room().id, w.form.floor.Get()))
	w.options.Set(false)
}

// checks are the commands that verified the project's missions, the latest first (tracked).
func (w *workCompose) checks() []string {
	id := w.form.project.Get()
	if id == "" {
		return nil
	}
	list := slices.DeleteFunc(slices.Clone(w.desk.deps.items()), func(it protocol.BotItem) bool {
		return it.Studio == nil || it.Studio.ProjectID != id || strings.TrimSpace(it.Studio.Check) == ""
	})
	slices.SortStableFunc(list, func(a, b protocol.BotItem) int { return b.CreatedAt.Compare(a.CreatedAt) })
	var out []string
	for _, it := range list {
		if c := strings.TrimSpace(it.Studio.Check); !slices.Contains(out, c) && len(out) < 5 {
			out = append(out, c)
		}
	}
	return out
}

// needsCheck reports whether the host refuses the order without a verification command (tracked).
func (w *workCompose) needsCheck() bool {
	room := w.form.room().id
	return w.to.Get().order() && w.form.project.Get() != "" && (room == "engineering" || room == "launch")
}

// sent remembers who the work went to, for the next time.
func (w *workCompose) sent(cx *core.Scope) {
	cx.PlayHaptic(core.HapticLight)
	key := w.to.GetUntracked().Key
	if key == "" || key == workAll {
		return
	}
	rest := slices.DeleteFunc(slices.Clone(w.recents.GetUntracked()), func(k string) bool { return k == key })
	list := append([]string{key}, rest...)
	if err := w.recents.Set(list[:min(len(list), workRecents)]); err != nil {
		w.app.NotifyError(err.Error())
	}
}

// ready reports whether the page can be sent (tracked).
func (w *workCompose) ready() bool {
	to, h := w.to.Get(), w.app.Home
	if to.Key == "" || !phone.Online(w.app) || strings.TrimSpace(w.read(to)) == "" {
		return false
	}
	switch {
	case !to.order() && to.Key != workAll:
		return h.Project() != nil && !h.Uploading()
	case w.desk.deps.game.Busy.Get() || !w.desk.deps.game.Ready.Get():
		return false
	case to.Key == workAll:
		return true
	case w.cycling():
		return !w.form.cannotCycle()
	}
	return !w.form.cannotQueue()
}

func (w *workCompose) cycling() bool { return w.form.canCycle() && w.form.cycling.Get() }

// deliver sends the text with the word the keyboard still composes.
func (w *workCompose) deliver(cx *core.Scope) { w.whole.Take(w.text, func() { w.send(cx) }) }

func (w *workCompose) send(cx *core.Scope) {
	if !core.Untracked(cx, w.ready) {
		return
	}
	app, to := w.app, w.to.GetUntracked()
	switch {
	case to.Key == workAll:
		text := strings.TrimSpace(w.all.GetUntracked())
		w.desk.broadcastText.Set(text)
		w.all.Set("")
		w.desk.sendBroadcast(false)
		w.sent(cx)
		w.close()
	case to.order():
		// The order's page opens once the host has it, which closes this one.
		w.sent(cx)
		cycle := core.Untracked(cx, w.cycling)
		cx.Untrack(func() { w.form.dispatch(false, cycle || w.form.cannotDispatch(), cycle) })
	default:
		// The task's workspace opens over Home, and back from it returns to the tab the page was over.
		if !core.Untracked(cx, app.HomeShown) {
			app.ActiveNav.Set(state.NavHome)
		}
		if app.Home.Dispatch(false) {
			w.sent(cx)
			w.close()
		}
	}
}

// meet calls everyone into the meeting room, about the text when there is one.
func (w *workCompose) meet(cx *core.Scope) {
	text, level := strings.TrimSpace(w.all.GetUntracked()), 0
	if !w.desk.allFloors.GetUntracked() {
		level = w.desk.deps.floorIndex.GetUntracked()
	}
	cx.PlayHaptic(core.HapticLight)
	w.desk.dispatch(protocol.StudioOrder{Room: "meeting", Level: level, Brief: cmp.Or(text, locales.PhoneMeeting(cx))}, "broadcast", func() {
		if strings.TrimSpace(w.all.GetUntracked()) == text {
			w.all.Set("")
		}
		w.close()
	})
}

func (w *workCompose) page(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	title := func() string {
		if w.to.Get().order() && w.form.continuing() {
			return locales.StudioContinue(cx)
		}
		return locales.PhoneNewConversation(cx)
	}
	header := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(56), Padding: core.Symmetric(0, 4), FlexShrink: core.NoShrink}, Children: []core.Node{
		phone.IconButton{TestID: "compose-close", Icon: lucide.X, Size: 24, Tint: colors.Text, Label: func() string { return locales.ActionClose(cx) }, OnPress: w.close},
		core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, Style: phone.TypeNavTitle.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), TextAlign: core.TextAlignCenter}), StyleFunc: theme.Colored(colors.Text)},
		phone.IconButton{TestID: "compose-find", Icon: lucide.Search, Tint: colors.Text, Label: func() string { return locales.PhWorkFind(cx) }, OnPress: func() { w.finding.Set(true) }},
	}}
	// On a phone on its side the keyboard leaves room for the header, the text and the page's foot. The rest comes back when the keyboard goes.
	env := cx.Env()
	tight := core.NewMemo(cx, func() bool {
		keyboard := env.KeyboardHeight()
		return keyboard > 0 && env.Window().Height-env.SafeArea().Top-keyboard < 280+40*core.Points(env.FontScale())
	}).Get
	roomy := func(kids ...core.Node) core.Node {
		return core.View{Style: core.Style{FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
			if tight() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: kids}
	}
	return core.View{TestID: "home-dispatch", OnFileDrop: w.app.Home.DropFiles, Style: phone.Fill.Merge(core.Style{Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter}), Children: []core.Node{
		core.Show{When: w.finding.Get, Then: w.find, Else: func(*core.Scope) core.Node { return header }},
		// The text and its place stay while the search lies over them.
		core.View{Style: phone.Fill, StyleFunc: func() core.Style {
			if w.finding.Get() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: []core.Node{
			roomy(phone.Strip{TestID: "compose-to", Small: true, Items: func() []phone.StripItem { return w.strip(cx) }, Selected: func(id string) bool { return w.to.Get().Key == id }, OnPress: func(id string) { w.pick(cx, id) }},
				phone.Hairline(cx, 0)),
			workText(cx, w),
			roomy(phoneAttachments(cx, w.app.Home), core.Show{When: func() bool { return w.to.Get().Provider != "" && w.app.Home.HasUnassigned() }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{AlignItems: core.AlignStart, Padding: core.Edges{Left: 8}}, Children: []core.Node{phone.TextAction(cx, "home-carry", func() string { return locales.ComposerRestorePrompt(cx) }, w.app.Home.CarryUnassigned)}}
			}},
				core.Show{When: func() bool { return w.to.Get().order() && w.form.blocked() != "" }, Then: func(cx *core.Scope) core.Node {
					return base.Button{TestID: "compose-blocked", LabelFunc: w.form.blocked, OnPress: func(core.PressEvent) { w.options.Set(true) }, Style: core.Style{MinHeight: core.Pt(phone.Target), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{phone.Label(w.form.blocked, phone.TypeBody, colors.Waiting, 2)}}
				}},
				w.chips(cx)),
			w.tools(cx, tight),
		}},
	}}
}

// pick chooses the recipient with key and goes on with the text.
func (w *workCompose) pick(cx *core.Scope, key string) {
	cx.Untrack(func() {
		all := w.everyone()
		if i := slices.IndexFunc(all, func(t workTo) bool { return t.Key == key }); i >= 0 && key != w.to.Get().Key {
			cx.PlayHaptic(core.HapticSelection)
			w.choose(cx, all[i])
		}
	})
	w.finding.Set(false)
	cx.Post(w.text.Focus)
}

// chips are the choices most work needs, over the keyboard: where it happens and how it is verified.
func (w *workCompose) chips(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	chip := func(id string, label func() string, press func(), children ...core.Node) core.Node {
		return base.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() }, Style: core.Style{MinWidth: core.Pt(phone.Target), Height: core.Pt(phone.Target), JustifyContent: core.JustifyCenter}, StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(-2)}
		}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Height: core.Pt(36), Padding: core.Symmetric(0, 11)}.Merge(phone.Rounded(phone.RadiusBox)), StyleFunc: theme.Filled(colors.Surface2), Children: children},
		}}
	}
	small := phone.TypeBody.Merge(core.Style{FontSize: 14, LineHeight: 20, FontWeight: ui.Medium, MaxWidth: core.Pt(180)})
	missing := func() bool { return !w.to.Get().order() && w.project() == "" }
	project := func() string {
		id := w.project()
		if name := phone.ProjectName(w.app, id); name != "" {
			return name
		}
		for _, p := range w.app.Projects.Get() {
			if p.ID == id && id != "" {
				return filepath.Base(p.Path)
			}
		}
		if w.to.Get().order() {
			return locales.StudioPractice(cx)
		}
		return locales.PhWorkPickProject(cx)
	}
	branched := func() bool {
		p := w.app.Home.Project()
		return w.to.Get().Provider != "" && p != nil && p.IsGitRepo
	}
	unchecked := func() bool { return w.needsCheck() && strings.TrimSpace(w.form.check.get()) == "" }
	unless := func(bad func() bool) func() core.Color {
		return func() core.Color {
			if bad() {
				return colors.Waiting()
			}
			return colors.Text()
		}
	}
	return core.Show{When: func() bool { return w.to.Get().Key != workAll }, Then: func(cx *core.Scope) core.Node {
		// The options stay at the end while the others scroll.
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 12}, FlexShrink: core.NoShrink}, Children: []core.Node{core.Scroll{Behavior: phone.Typing, TestID: "compose-chips", Horizontal: true, HideIndicator: true, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Left: phone.Inset, Right: 8}}, Children: []core.Node{
			chip("home-project", func() string { return locales.HomeProject(cx) + ", " + project() }, func() { w.projects.Set(true) },
				core.Show{When: func() bool { return w.project() != "" }, Then: func(cx *core.Scope) core.Node { return workProjectTile(cx, w.project, project) }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.Folder, 17, unless(missing)) }},
				phone.Label(project, small, unless(missing), 1)),
			core.Show{When: branched, Then: func(cx *core.Scope) core.Node {
				text := func() string { return w.branch(cx) }
				return chip("home-branch", func() string { return locales.PhWorkBranch(cx) + ", " + text() }, func() { w.branches.Set(true) }, theme.Icon(lucide.GitBranch, 16, colors.Text), phone.Label(text, small, colors.Text, 1))
			}},
			core.Show{When: func() bool { return w.to.Get().order() && w.form.project.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				icon := lucide.CircleCheck
				return core.Show{When: func() bool { return strings.TrimSpace(w.form.check.get()) != "" }, Then: func(cx *core.Scope) core.Node {
					return chip("compose-check", func() string { return locales.StudioCheck(cx) + ", " + w.form.check.get() }, func() { w.checking.Set(true) }, theme.Icon(icon, 16, colors.Text), phone.Label(w.form.check.get, phone.TypeMono.Merge(core.Style{FontSize: 13.5, MaxWidth: core.Pt(190)}), colors.Text, 1))
				}, Else: func(cx *core.Scope) core.Node {
					label := func() string { return locales.StudioCheck(cx) }
					return chip("compose-check", label, func() { w.checking.Set(true) }, theme.Icon(icon, 16, unless(unchecked)), phone.Label(label, small, unless(unchecked), 1))
				}}
			}},
		}}}}, chip("compose-options", func() string { return locales.PhWorkOptions(cx) }, func() { w.options.Set(true) }, theme.Icon(lucide.SlidersHorizontal, 17, colors.Text))}}
	}}
}

// workProjectTile is a project as a letter on its color.
func workProjectTile(cx *core.Scope, id, name func() string) core.Node {
	letter := phone.Label(func() string { return phone.Initial(name()) }, core.Style{FontSize: 11, LineHeight: 14, FontWeight: ui.Bold}, func() core.Color { return core.RGB(0xFFFFFF) }, 1)
	letter.NoFontScaling = true
	return core.View{Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}.Merge(phone.Rounded(5)), StyleFunc: func() core.Style {
		return core.Style{Background: theme.IdentityFill(theme.DeriveIdentityName(id()))}
	}, Children: []core.Node{letter}}
}

// branch is where a session's changes go: a branch of its own, named by what it starts from when that is no default, or the one that is checked out.
func (w *workCompose) branch(cx *core.Scope) string {
	h := w.app.Home
	p := h.Project()
	if p == nil {
		return ""
	}
	if h.Worktree.Get() || h.Count.Get() > 1 {
		if b := h.BaseBranch(); b != "" && b != p.DefaultBranch {
			return b
		}
		return locales.PhoneNewBranch(cx)
	}
	for _, c := range h.ProjectChoices("") {
		if c.Project.ID == p.ID && c.Branch != "" {
			return c.Branch
		}
	}
	return cmp.Or(p.DefaultBranch, locales.HomeBranchDefault(cx))
}

// tools are the page's foot: what goes in by other means than the keyboard, and what sends it.
func (w *workCompose) tools(cx *core.Scope, tight func() bool) core.Node {
	colors, h := phone.ColorsOf(cx), w.app.Home
	everyone := func() bool { return w.to.Get().Key == workAll }
	offline := func() bool { return !phone.Online(w.app) }
	idle := func() bool { return !w.ready() }
	name := func() string { return w.name(cx, w.to.Get()) }
	label := func() string {
		to := w.to.Get()
		switch {
		case offline():
			return locales.PhWorkOffline(cx)
		case everyone():
			return locales.PhWorkSendAll(cx)
		case !to.order():
			return locales.PhWorkStart(cx)
		case w.cycling():
			return locales.StudioCycleStart(cx)
		case w.form.native.Get() || w.form.swarm():
			return locales.StudioSwarmRun(cx)
		case w.form.continuing() && w.form.cannotDispatch() && !w.form.cannotQueue():
			return locales.StudioAddQueue(cx)
		case to.Key == workAuto:
			return locales.StudioControlDispatch(cx)
		case to.Staff != "" && w.desk.byID()[to.Staff].BotID != w.form.lead.Get():
			// The host takes a lead and no other name, so somebody without a bot gets it through their department.
			return locales.PhWorkAssign(cx, w.desk.place(w.form.room().id, w.form.floor.Get()))
		}
		return locales.PhWorkAssign(cx, name())
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinHeight: core.Pt(58), Padding: core.Edges{Top: 4, Left: 6, Right: 10, Bottom: 8}, FlexShrink: core.NoShrink}, Children: []core.Node{
		core.Show{When: func() bool { return w.to.Get().Provider != "" }, Then: func(cx *core.Scope) core.Node {
			add := func() string { return locales.ComposerAttach(cx) }
			return phone.IconButton{TestID: "compose-attach", Icon: lucide.Plus, Size: 25, Tint: colors.Text, Label: add, Disabled: func() bool { return h.Project() == nil || offline() }, OnPress: func() {
				cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: add()}, func(files []core.File, err error) {
					if err != nil {
						w.app.NotifyError(err.Error())
						return
					}
					for _, f := range files {
						if f.Path != "" {
							h.AttachFile(f.Path)
						}
					}
				})
			}}
		}},
		workMic(cx, w),
		// An iPhone's keyboard has no key that puts it away, and what a tap beside the text would do that on is hidden with the rest.
		core.Show{When: tight, Then: func(cx *core.Scope) core.Node {
			return phone.IconButton{TestID: "compose-keyboard-hide", Icon: lucide.ChevronDown, Tint: colors.Text, Label: func() string { return locales.PhThreadKeyboard(cx) }, OnPress: cx.DismissKeyboard}
		}},
		core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}},
		core.Show{When: everyone, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "compose-meet", Icon: lucide.Presentation, Text: func() string { return locales.PhWorkMeeting(cx) }, Disabled: func() bool {
				return offline() || w.desk.deps.game.Busy.Get() || !w.desk.deps.game.Ready.Get()
			}, OnPress: func() { w.whole.Take(w.text, func() { w.meet(cx) }) }}
		}},
		core.View{Style: core.Style{MinWidth: core.Pt(112), MaxWidth: core.Pct(70), FlexShrink: core.Shrink(1), Margin: core.Edges{Left: 4}}, Children: []core.Node{
			phone.Button{TestID: "home-dispatch-send", Kind: phone.Primary, Text: label, Disabled: idle, Busy: func() bool { return w.to.Get().Provider == "" && w.desk.deps.game.Busy.Get() }, OnPress: func() { w.deliver(cx) }},
		}},
	}}
}
