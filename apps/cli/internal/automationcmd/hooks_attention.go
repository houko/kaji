//go:build !js

package automationcmd

import (
	"io"
	"os"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/terminal/agenthooks"
)

// hookActivityState is the state `kaji hooks` reports to the daemon's /hooks/activity for a provider hook event. What some of Claude Code's events mean is only in the hook's stdin payload, which the daemon never sees; every other event reports itself and the daemon maps it.
func hookActivityState(provider, event string, stdin *os.File) string {
	if !strings.EqualFold(provider, "claude") {
		return event
	}
	switch event {
	case "Notification", "PostToolUse", "PostToolUseFailure":
	default:
		return event
	}
	return agenthooks.ResolveActivity(provider, event, func() string {
		if stdin == nil {
			return ""
		}
		if fi, err := stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice != 0 {
			return ""
		}
		b, _ := io.ReadAll(io.LimitReader(stdin, 1<<20))
		return string(b)
	})
}
