package thread

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneTurnInterrupted is TurnInterruptedRow in a conversation on the phone.
func PhoneTurnInterrupted(cx *core.Scope, item func() protocol.TimelineItem) core.Node {
	return phoneNote(cx, lucide.CircleStop, phone.ColorsOf(cx).Faint, func() string {
		return workspace.TurnInterruptedText(cx, item(), func(d time.Duration) string { return phoneSpan(cx, d) })
	})
}
