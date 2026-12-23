package screens

import (
	"fmt"
	"reflect"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// practiceProject is the new order's choice of no project: the demo team in its practice folder.
	practiceProject = "-"
	// answerShown is how long an answered row says so before it leaves, and answerWait how long it stays for the host to take the answer.
	answerShown = 1500 * time.Millisecond
	answerWait  = 10 * time.Second
)

// heldAnswer keeps an answered employee where they are, as they were, while the answer shows.
type heldAnswer struct {
	Emp  controlEmployee
	Need controlNeed
	Text string
	At   time.Time
}

// controlPhone is the company's roster for the phone: a page for one employee, and the sheet of a new order.
type controlPhone struct {
	*controlDesk
	cx      *core.Scope
	app     *state.AppState
	colors  phone.Colors
	project *core.Signal[string]
	// openOrder shows an order's page.
	openOrder func(id string)

	held *core.Signal[map[string]heldAnswer]
	// now is the roster on the floors in scope, with the answered employees as they were.
	now  func() []controlEmployee
	byID func() map[string]controlEmployee

	target     *core.Signal[controlTarget]
	recipients *core.Signal[bool]
	check      *core.Signal[string]
}

// newControlPhone is the company's roster and orders for the phone's pages. It lives as long as the shell shows its host, so the pages keep what was typed and answered.
func newControlPhone(cx *core.Scope, deps controlRoomDeps, project *core.Signal[string], openOrder func(string)) *controlPhone {
	c := &controlPhone{
		controlDesk: newControlDesk(cx, deps), cx: cx, app: deps.app, colors: phone.ColorsOf(cx), project: project, openOrder: openOrder,
		held:   core.NewSignalFunc(cx, map[string]heldAnswer{}, func(a, b map[string]heldAnswer) bool { return false }),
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
		id := staff.Get()
		if _, workspace := state.ContactWorkspace(id); id != "" && !workspace && deps.game.Ready.Get() && deps.game.StaffRead.Get() {
			if _, ok := c.byID()[id]; !ok {
				cx.Untrack(func() { staff.Set("") })
			}
		}
	})
	return c
}

func (c *controlPhone) online() bool { return phone.Online(c.app) }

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

func (c *controlPhone) openStaff(e controlEmployee) {
	c.moveLevel.Set(e.Level)
	c.moveRoom.Set(e.Room)
	if e.ID != c.app.Shell.StaffID.GetUntracked() {
		c.commandText.Set("")
	}
	c.app.Shell.OpenContact(e.ID)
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
			ui.Icon(lucide.Check, 18, c.colors.Up), phone.Label(given, phone.TypeBody, c.colors.Muted, 1),
		}}
	}, Else: func(*core.Scope) core.Node { return answers }}
}

func (c *controlPhone) accept(cx *core.Scope, e controlEmployee) {
	if it := c.deps.find(e.MissionID); it.ID != "" {
		c.answer(e, locales.StudioAccepted(cx), func() { c.deps.game.Accept(it) })
	}
}
