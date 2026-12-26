package forms

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// TimeChoice is a dialog that picks a time for something: it is open while subject names what the time is for, and save gets that name with the time. Its test IDs start with id.
type TimeChoice struct {
	ID            string
	Subject       *core.Signal[string]
	Title, Action func() string
	Save          func(subject string, t time.Time)
}
