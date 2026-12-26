package company

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MissionLook draws the parts a mission's detail is made of, so that the office's desk and the phone's page share what they say and do.
type MissionLook struct {
	// small opens or changes something here, act sends something to the host, and danger ends something there.
	Small, Act, Danger func(id string, icon func() *core.SVG, title func() string, press func()) core.Node
	Line               func(...core.Node) core.Node
	Block              func(id string, children []core.Node) core.Node
	Say                func(text func() string, size core.Points, weight core.FontWeight, tint func() core.Color) core.Node
	Prose              func(core.Text) core.Node
	Field              func(motion.Input) core.Node
	// run is the one press that moves the work on, and quote sets a proposal apart.
	Run   func(motion.Action) core.Node
	Quote func(...core.Node) core.Node
	// rows lays out what may hold a bare small, act or danger, which on a phone is a row across the page.
	Rows      func(...core.Node) []core.Node
	Bad, Good func() core.Color
}

// Acceptable reports whether a mission in review passed what it had to: its quality review and its own command.
func Acceptable(it protocol.BotItem) bool {
	e := it.Studio.Evidence
	return it.Studio.QualityApproved() && (e == nil || e.Failure == "" && (it.Studio.Check == "" || e.Passed()))
}
