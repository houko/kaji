package theme

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StateBucketDot is the status dot color for a session or workspace state bucket (protocol.Bucket*): amber when the user must answer, red for an unread error, blue while working or waiting for a usage limit to reset, green for an unread finish, and done (a quiet color) once everything is read.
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

// WaitingLabel says what a session that ended its turn waits for, "" when it does not wait.
func WaitingLabel(cx *core.Scope, a protocol.SessionSnapshot) string {
	w := a.WaitingOn
	switch {
	case w == nil:
		return ""
	case w.Lock != "":
		return locales.AttentionWaitingLock(cx, w.Lock)
	}
	return locales.AttentionWaitingSessions(cx, len(w.SessionIDs)+w.Subagents)
}

// ActivityLabel names what a session does, "" when that says no more than that it works or is idle.
func ActivityLabel(cx *core.Scope, k protocol.ActivityKind) string {
	switch k {
	case protocol.ActivityWriting:
		return locales.ActivityWriting(cx)
	case protocol.ActivityTesting:
		return locales.ActivityTesting(cx)
	case protocol.ActivityBuilding:
		return locales.ActivityBuilding(cx)
	case protocol.ActivityReading:
		return locales.ActivityReading(cx)
	case protocol.ActivityCommand:
		return locales.ActivityCommand(cx)
	case protocol.ActivityWaiting:
		return locales.ActivityWaiting(cx)
	}
	return ""
}

// WorkingLabel says what the working sessions of workspace wsID do, or else what top, the session that carries the workspace, waits for; "" when neither is known.
func WorkingLabel(cx *core.Scope, sessions []protocol.SessionSnapshot, wsID string, top protocol.SessionSnapshot) string {
	kind := state.WorkspaceActivity(sessions, wsID)
	if kind == protocol.ActivityWaiting {
		return cmp.Or(WaitingLabel(cx, top), ActivityLabel(cx, kind))
	}
	return cmp.Or(ActivityLabel(cx, kind), WaitingLabel(cx, top))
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
