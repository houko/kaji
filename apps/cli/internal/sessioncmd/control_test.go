//go:build !js

package sessioncmd

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWaitedFor(t *testing.T) {
	for want, w := range map[string]protocol.ControlNeedsInput{
		"under 1m":     {AgeSeconds: 59},
		"9m":           {AgeSeconds: 9*60 + 59},
		"10m (stuck)":  {AgeSeconds: 600, Stuck: true},
		"3h0m (stuck)": {AgeSeconds: 3 * 3600, Stuck: true},
	} {
		if got := waitedFor(w); got != want {
			t.Errorf("%d seconds: %q, want %q", w.AgeSeconds, got, want)
		}
	}
}
