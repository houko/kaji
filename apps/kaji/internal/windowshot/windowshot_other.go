//go:build !darwin || ios

package windowshot

import (
	"context"
	"errors"
)

// Supported reports whether Front works on this platform.
const Supported = false

// Front takes a picture of the window in front, on macOS only.
func Front(context.Context, int) (Picture, error) {
	return Picture{}, errors.ErrUnsupported
}
