package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TimelineErrorText is a timeline error row's message in the app's language: a turn the stall watchdog or the repeat guard stopped is described from its details, any other error keeps the daemon's text.
func TimelineErrorText(cx *core.Scope, item protocol.TimelineItem) string {
	switch {
	case item.ErrorCode == protocol.ErrorCodeTurnStalled && item.Stall != nil:
		return locales.SessionTurnStalled(cx, strconv.Itoa(item.Stall.Minutes))
	case item.ErrorCode == protocol.ErrorCodeTurnRepeated && item.Repeat != nil:
		return locales.SessionTurnRepeated(cx)
	}
	return item.Text
}

// TimelineErrorDetail is the secondary line of a timeline error row: the tools a stalled turn left running or the call a stuck turn repeated, or "" when there is none.
func TimelineErrorDetail(cx *core.Scope, item protocol.TimelineItem) string {
	switch {
	case item.ErrorCode == protocol.ErrorCodeTurnStalled && item.Stall != nil && len(item.Stall.InFlightTools) > 0:
		return locales.SessionTurnStalledTools(cx, strings.Join(item.Stall.InFlightTools, ", "))
	case item.ErrorCode == protocol.ErrorCodeTurnRepeated && item.Repeat != nil:
		return locales.SessionTurnRepeatedCall(cx, item.Repeat.Tool, strconv.Itoa(item.Repeat.Calls))
	}
	return ""
}
