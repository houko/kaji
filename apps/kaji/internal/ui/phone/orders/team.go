package orders

import (
	"cmp"

	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
)

// TeamPlace is e's own department, whichever one their order belongs to.
func TeamPlace(e companydata.ControlEmployee) (at struct {
	Room  string
	Level int
}) {
	at.Room, at.Level = e.Room, e.Level
	if e.StaffRecord != nil {
		at.Room, at.Level = cmp.Or(e.StaffRecord.Room, "product"), e.StaffRecord.Level
	}
	return at
}
