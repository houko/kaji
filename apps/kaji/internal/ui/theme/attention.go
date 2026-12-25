package theme

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StateBucketDot is the status dot color for an agent or workspace state bucket (protocol.Bucket*): amber when the user must answer, red for an unread error, blue while working or waiting for a usage limit to reset, green for an unread finish, and done (a quiet color) once everything is read.
func StateBucketDot(bucket string, dark bool, done core.Color) core.Color {
	switch bucket {
	case protocol.BucketNeedsInput:
		return DotWarning(dark)
	case protocol.BucketFailed:
		return DotDanger(dark)
	case protocol.BucketRunning, protocol.BucketWaitingReset:
		return DotRunning(dark)
	case protocol.BucketAttention:
		return DotSuccess(dark)
	}
	return done
}

// AttentionGlyph is the shape of an attention kind, so state reads without color: a shield for a permission prompt, a question mark for a question or plan, a cross for a failure, an hourglass for a usage limit waiting for its reset, a check for an unread finish, a half-filled circle while working, a moon while snoozed and an empty circle when idle.
func AttentionGlyph(k state.AttentionKind) func() *core.SVG {
	switch k {
	case state.AttentionPermission:
		return lucide.ShieldAlert
	case state.AttentionQuestion:
		return lucide.CircleQuestionMark
	case state.AttentionFailed:
		return lucide.CircleX
	case state.AttentionUsageLimited:
		return lucide.Hourglass
	case state.AttentionReady:
		return lucide.CircleCheck
	case state.AttentionWorking:
		return lucide.Contrast
	case state.AttentionSnoozed:
		return lucide.Moon
	case state.AttentionIdle:
		return lucide.Circle
	}
	return nil
}

// AttentionColor is the glyph color of an attention kind, the hues of StateBucketDot as text: amber when the user must answer, red for an unread error, blue while working or waiting for a usage limit to reset, green for an unread finish, and quiet (a faint color) when snoozed or idle.
func AttentionColor(k state.AttentionKind, dark bool, quiet core.Color) core.Color {
	switch k {
	case state.AttentionPermission, state.AttentionQuestion:
		return TextWarning(dark)
	case state.AttentionFailed:
		return TextDanger(dark)
	case state.AttentionUsageLimited, state.AttentionWorking:
		return TextRunning(dark)
	case state.AttentionReady:
		return TextSuccess(dark)
	case state.AttentionSnoozed, state.AttentionIdle:
		return quiet
	}
	return quiet
}

// WaitingLabel says what an agent that ended its turn waits for, "" when it does not wait.
func WaitingLabel(cx *core.Scope, a protocol.AgentSnapshot) string {
	w := a.WaitingOn
	switch {
	case w == nil:
		return ""
	case w.Lock != "":
		return locales.AttentionWaitingLock(cx, w.Lock)
	}
	return locales.AttentionWaitingAgents(cx, len(w.AgentIDs)+w.Subagents)
}

// DoingLabel says what the running turn of an agent does, "" when no turn runs or its host does not say.
func DoingLabel(cx *core.Scope, a protocol.AgentSnapshot) string {
	if a.Doing == nil || protocol.DoingOf(a) != a.Doing.Kind {
		return ""
	}
	switch a.Doing.Kind {
	case protocol.DoingThinking:
		return locales.DoingThinking(cx)
	case protocol.DoingReading:
		return locales.DoingReading(cx)
	case protocol.DoingCoding:
		return locales.DoingCoding(cx)
	case protocol.DoingTesting:
		return locales.DoingTesting(cx)
	case protocol.DoingCompiling:
		return locales.DoingCompiling(cx)
	case protocol.DoingCommand:
		return locales.DoingCommand(cx)
	case protocol.DoingTool:
		return locales.DoingTool(cx)
	case protocol.DoingWaiting:
		return locales.DoingWaiting(cx)
	}
	return ""
}

// AttentionLabel names an attention kind for assistive technology.
func AttentionLabel(cx *core.Scope, k state.AttentionKind) string {
	switch k {
	case state.AttentionPermission:
		return locales.AttentionNeedsPermission(cx)
	case state.AttentionQuestion:
		return locales.AttentionHasQuestion(cx)
	case state.AttentionFailed:
		return locales.AttentionFailed(cx)
	case state.AttentionUsageLimited:
		return locales.AttentionUsageLimited(cx)
	case state.AttentionReady:
		return locales.AttentionReady(cx)
	case state.AttentionWorking:
		return locales.AttentionWorking(cx)
	case state.AttentionSnoozed:
		return locales.AttentionSnoozed(cx)
	case state.AttentionIdle:
		return locales.AttentionIdle(cx)
	}
	return ""
}
