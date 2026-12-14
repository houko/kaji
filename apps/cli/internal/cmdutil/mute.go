//go:build !js

package cmdutil

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func MuteFlagSet(cmd *cobra.Command, forDur *string, off *bool) {
	f := cmd.Flags()
	f.StringVar(forDur, "for", "", "Mute for a duration such as 1h or 90m instead of until unmuted")
	f.BoolVar(off, "off", false, "Unmute")
}

// MuteFlags turns --for and --off into a mute request's state: muted until now+--for, muted indefinitely without flags, or unmuted with --off.
func MuteFlags(forDur string, off bool, now time.Time) (bool, *time.Time, error) {
	forDur = strings.TrimSpace(forDur)
	switch {
	case off && forDur != "":
		return false, nil, errors.New("pass at most one of --for and --off")
	case off:
		return false, nil, nil
	case forDur == "":
		return true, nil, nil
	}
	d, err := time.ParseDuration(forDur)
	if err != nil || d <= 0 {
		return false, nil, fmt.Errorf("--for must be a positive duration such as 1h or 90m")
	}
	t := now.Add(d)
	return true, &t, nil
}

func DescribeMute(muted bool, until *time.Time) string {
	switch {
	case !muted:
		return "notifications on"
	case until == nil:
		return "muted"
	}
	return "muted until " + until.Local().Format("2006-01-02 15:04")
}
