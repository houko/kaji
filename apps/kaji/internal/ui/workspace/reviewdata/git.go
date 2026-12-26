package reviewdata

import (
	"github.com/nsgo-dev/nsgo/core"
)

// Saying is a string of the catalog as a control's text.
func Saying(cx *core.Scope, text func(*core.Scope) string) func() string {
	return func() string { return text(cx) }
}
