package preferences

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
)

// The phone's pages of a bot and of a group: who it is and the actions under ⋯ in the header, the tabs as a segmented control, and the message field at the foot. The Team tab lists them.

func PhoneMenu(cx *core.Scope, testID string, icon func() *core.SVG, label func() string, items func(closeThen func(func()) func()) []core.Node) core.Node {
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	return motion.Menu{
		TestID:       testID,
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		LabelFunc:    label,
		Trigger:      ui.Button{LabelFunc: label, Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target)}},
		Face:         phone.IconMenuFace(cx, icon),
		Children:     items(closeThen),
	}
}
