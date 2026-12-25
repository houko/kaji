package screens

import (
	"fmt"
	"reflect"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// practiceProject is the new order's choice of no project: the demo team in its practice folder.
const practiceProject = "-"

// controlPhone is the company's roster for the phone: a page for one employee, and the sheet of a new order.
type controlPhone struct {
	*controlDesk
	cx      *core.Scope
	app     *state.AppState
	project *core.Signal[string]
	// now is the roster on the floors in scope.
	now  func() []controlEmployee
	byID func() map[string]controlEmployee
}

// newControlPhone is the company's roster and orders for the phone's pages. It lives as long as the shell shows its host, so the pages keep what was typed.
func newControlPhone(cx *core.Scope, deps controlRoomDeps, project *core.Signal[string]) *controlPhone {
	c := &controlPhone{
		controlDesk: newControlDesk(cx, deps), cx: cx, app: deps.app, project: project,
	}
	c.now = core.NewMemoFunc(cx, func() []controlEmployee {
		return speakForOrders(c.roster(), func(id string) string {
			if it := deps.find(id); it.Studio != nil {
				return it.Studio.Lead
			}
			return ""
		})
	}, func(a, b []controlEmployee) bool { return reflect.DeepEqual(a, b) }).Get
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
	if e.SessionID != "" {
		c.cx.PlayHaptic(core.HapticLight)
		c.app.Bots.StopSession(e.SessionID)
		return
	}
	c.control(e, "stop")
}
