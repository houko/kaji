//go:build !js

package automationcmd

import (
	"encoding/json"
	"io"
	"os"
	"strings"
)

// hookActivityState is the state `kaji hooks` reports for a provider hook event. Claude Code fires Notification for several reasons and only an idle prompt means the agent waits for input, which the hook's stdin payload tells (as Paseo's claude hook provider reads it); every other event reports itself and the daemon maps it.
func hookActivityState(provider, event string, stdin *os.File) string {
	if !strings.EqualFold(provider, "claude") || event != "Notification" {
		return event
	}
	if stdin == nil {
		return ""
	}
	if fi, err := stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice != 0 {
		return ""
	}
	return claudeNotificationState(io.LimitReader(stdin, 1<<20))
}

func claudeNotificationState(r io.Reader) string {
	var payload struct {
		NotificationType string `json:"notification_type"`
	}
	if err := json.NewDecoder(r).Decode(&payload); err != nil {
		return ""
	}
	if payload.NotificationType == "idle_prompt" {
		return "needs-input"
	}
	return ""
}
