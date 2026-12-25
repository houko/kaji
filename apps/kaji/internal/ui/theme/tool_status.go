package theme

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolStatusLabel says how a tool call stands, with what is known of why it failed, "" for a call without a status. A status this version does not know shows as the host sent it.
func ToolStatusLabel(cx *core.Scope, it protocol.TimelineItem) string {
	if chatview.CallFailed(it) {
		d := it.Detail
		if d != nil && d.ExitCode != nil && *d.ExitCode != 0 {
			return locales.ToolStatusFailedExit(cx, strconv.Itoa(*d.ExitCode))
		}
		if d != nil {
			if first, _, _ := strings.Cut(strings.TrimSpace(d.Output), "\n"); first != "" {
				return locales.SubagentStatusFailed(cx) + ": " + protocol.PreviewText(first)
			}
		}
		return locales.SubagentStatusFailed(cx)
	}
	switch it.ToolStatus {
	case protocol.ToolCallRunning:
		return locales.SubagentStatusRunning(cx)
	case protocol.ToolCallWaiting:
		return locales.ToolStatusWaiting(cx)
	case protocol.ToolCallCompleted:
		return locales.SubagentStatusCompleted(cx)
	case protocol.ToolCallCanceled:
		return locales.SubagentStatusCanceled(cx)
	}
	return string(it.ToolStatus)
}

// ToolStatusMark is how a tool call's row shows its status: a spinner while it runs, a sign in the danger color once it failed, words for the rest, and nothing to see for a call that worked, which only assistive technology hears of.
func ToolStatusMark(cx *core.Scope, item func() protocol.TimelineItem) core.Node {
	colors := ui.ColorsOf(cx)
	label := func() string { return ToolStatusLabel(cx, item()) }
	// The output of a running call changes the item many times a second, which must not start its spinner over.
	status := core.NewMemo(cx, func() protocol.ToolCallStatus {
		it := item()
		if chatview.CallFailed(it) {
			return protocol.ToolCallFailed
		}
		return it.ToolStatus
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch status.Get() {
		case "":
			return core.Group{}
		case protocol.ToolCallRunning:
			return ui.Spinner{TestID: "tool-status-running", Size: 12, LabelFunc: label}
		case protocol.ToolCallCompleted:
			return core.View{TestID: "tool-status-completed", Role: core.RoleImage, LabelFunc: label, Style: core.Style{Width: core.Pt(1), Height: core.Pt(1), FlexShrink: core.NoShrink}}
		case protocol.ToolCallFailed:
			return ui.Tooltip{TextFunc: label, Style: core.Style{FlexShrink: core.NoShrink}, Trigger: core.Icon{
				TestID:    "tool-status-failed",
				LabelFunc: label,
				SVGFunc:   lucide.CircleX,
				Style:     core.Style{Width: core.Pt(14), Height: core.Pt(14)},
				StyleFunc: func() core.Style { return core.Style{Color: StatusDanger(cx.Dark())} },
			}}
		}
		text := Textf(label, 11.5, ui.Regular, colors.Muted)
		text.TestID, text.MaxLines, text.Style.FlexShrink = "tool-status-text", 1, core.NoShrink
		return text
	})
}
