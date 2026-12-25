package shellkit

import (
	"strconv"
	"time"
)

var (
	shortSecs  [60]string
	shortMins  [60]string
	shortHours [48]string
	shortDays  [100]string
)

func init() {
	for i := range shortSecs {
		shortSecs[i] = strconv.Itoa(i) + "s"
	}
	for i := range shortMins {
		shortMins[i] = strconv.Itoa(i) + "m"
	}
	for i := range shortHours {
		shortHours[i] = strconv.Itoa(i) + "h"
	}
	for i := range shortDays {
		shortDays[i] = strconv.Itoa(i) + "d"
	}
}

// ShortDuration renders an elapsed time as 45s, 12m, 3h or 2d.
func ShortDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return shortSecs[int(max(d, 0)/time.Second)]
	case d < time.Hour:
		return shortMins[int(d/time.Minute)]
	case d < 48*time.Hour:
		return shortHours[int(d/time.Hour)]
	default:
		days := int(d / (24 * time.Hour))
		if days >= 0 && days < len(shortDays) {
			return shortDays[days]
		}
		var buf [24]byte
		b := strconv.AppendInt(buf[:0], int64(days), 10)
		b = append(b, 'd')
		return string(b)
	}
}
