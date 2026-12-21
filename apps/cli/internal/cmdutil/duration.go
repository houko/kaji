//go:build !js

package cmdutil

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ParseDurationFlag accepts durations with day and week units (30s, 5m, 1h, 1d12h; see protocol.ParseDuration) or a bare number of seconds.
func ParseDurationFlag(name, raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	if n, err := strconv.ParseFloat(raw, 64); err == nil {
		if n <= 0 {
			return 0, fmt.Errorf("%s must be positive", name)
		}
		return time.Duration(n * float64(time.Second)), nil
	}
	d, err := protocol.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s must be positive", name)
	}
	return d, nil
}
