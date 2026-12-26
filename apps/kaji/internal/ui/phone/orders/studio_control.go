package orders

import (
	"fmt"
	"reflect"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PracticeProject is the new order's choice of no project: the demo team in its practice folder.
const PracticeProject = "-"

// ControlPhone is the company's roster for the phone: a page for one employee, and the sheet of a new order.
type ControlPhone struct {
	*companydata.ControlDesk
	cx      *core.Scope
	app     *state.AppState
	project *core.Signal[string]
	// now is the roster on the floors in scope.
	Now  func() []companydata.ControlEmployee
	ByID func() map[string]companydata.ControlEmployee
}

// NewControlPhone is the company's roster and orders for the phone's pages. It lives as long as the shell shows its host, so the pages keep what was typed.
func NewControlPhone(cx *core.Scope, deps companydata.ControlRoomDeps, project *core.Signal[string]) *ControlPhone {
	c := &ControlPhone{
		ControlDesk: companydata.NewControlDesk(cx, deps), cx: cx, app: deps.App, project: project,
	}
	c.Now = core.NewMemoFunc(cx, func() []companydata.ControlEmployee {
		return companydata.SpeakForOrders(c.Roster(), func(id string) string {
			if it := deps.Find(id); it.Studio != nil {
				return it.Studio.Lead
			}
			return ""
		})
	}, func(a, b []companydata.ControlEmployee) bool { return reflect.DeepEqual(a, b) }).Get
	c.ByID = core.NewMemoFunc(cx, func() map[string]companydata.ControlEmployee {
		out := map[string]companydata.ControlEmployee{}
		for _, e := range c.Now() {
			out[e.ID] = e
		}
		return out
	}, func(a, b map[string]companydata.ControlEmployee) bool { return false }).Get

	// An employee who left the roster closes their page.
	staff := c.app.Shell.StaffID
	cx.Effect(func() {
		id := staff.Get()
		if _, workspace := state.ContactWorkspace(id); id != "" && !workspace && deps.Game.Ready.Get() && deps.Game.StaffRead.Get() {
			if _, ok := c.ByID()[id]; !ok {
				cx.Untrack(func() { staff.Set("") })
			}
		}
	})
	return c
}

func (c *ControlPhone) online() bool { return phone.Online(c.app) }

// department is where e sits: the room, with its floor in a company that has more than one.
func (c *ControlPhone) department(e companydata.ControlEmployee) string {
	if e.Standalone {
		return locales.StudioControlStandalone(c.cx)
	}
	return c.Place(e.Room, e.Level)
}

func (c *ControlPhone) Place(room string, level int) string {
	name := c.Deps.RoomName(room, level)
	if c.Deps.Floors() > 1 {
		return fmt.Sprintf("%dF · %s", level+1, name)
	}
	return name
}

func (c *ControlPhone) Control(e companydata.ControlEmployee, action string) {
	it := c.Deps.Find(e.MissionID)
	if it.ID == "" || !c.online() {
		return
	}
	check := ""
	if action == "recheck" {
		check = e.MissionCheck
	}
	c.cx.PlayHaptic(core.HapticLight)
	c.Deps.Game.Control(it, action, check)
}

func (c *ControlPhone) Stop(e companydata.ControlEmployee) {
	if !c.online() {
		return
	}
	if e.SessionID != "" {
		c.cx.PlayHaptic(core.HapticLight)
		c.app.Bots.StopSession(e.SessionID)
		return
	}
	c.Control(e, "stop")
}
