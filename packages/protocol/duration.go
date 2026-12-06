package protocol

import (
	"fmt"
	"strings"
	"time"

	"github.com/xhit/go-str2duration/v2"
)

// ParseDuration parses a duration written as Go duration units plus days ("d", 24h) and weeks ("w", 7d), in any combination and with fractions, such as "90s", "1h30m", "2d", "1.5d", "1d12h" or "2w". It is case-insensitive and ignores surrounding space; the sign is kept, so callers that need a positive interval check it themselves.
func ParseDuration(raw string) (time.Duration, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	d, err := str2duration.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	return d, nil
}
