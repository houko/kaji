package hostview

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PressureShown reports whether the active host runs short of something and the user has not hidden it (tracked).
func PressureShown(app *state.AppState) bool { return app.Resources.Notice() != nil }

// PressureTitle names what the host runs short of, a protocol.Pressure kind.
func PressureTitle(cx *core.Scope, kind string) string {
	switch kind {
	case protocol.PressureDisk:
		return locales.PressureDiskTitle(cx)
	case protocol.PressureCPU:
		return locales.PressureCPUTitle(cx)
	}
	return locales.PressureMemoryTitle(cx)
}

// PressureHideItems are the choices of how long to hide the notice on this device, each calling chosen.
func PressureHideItems(cx *core.Scope, app *state.AppState, chosen func()) []core.Node {
	item := func(span, testID string, label func() string) core.Node {
		return motion.MenuItem{TestID: testID, TextFunc: label, OnSelect: func() {
			app.Resources.DismissNotice(span)
			chosen()
		}}
	}
	return []core.Node{
		item(state.PressureHideUntilClear, "host-pressure-hide-clear", func() string { return locales.PressureHideUntilClear(cx) }),
		item(state.PressureHideHour, "host-pressure-hide-hour", func() string { return locales.PressureHideHour(cx) }),
		item(state.PressureHideTomorrow, "host-pressure-hide-tomorrow", func() string { return locales.PressureHideTomorrow(cx) }),
	}
}

// PressureAmount is how much of the scarce resource a process tree uses.
func PressureAmount(cx *core.Scope, kind string, u protocol.ResourceUsage) string {
	if kind == protocol.PressureCPU {
		return locales.MachineCPU(cx, usageview.FormatPercent(math.Round(u.CPUPercent)))
	}
	return state.FormatBytes(u.MemoryBytes)
}
