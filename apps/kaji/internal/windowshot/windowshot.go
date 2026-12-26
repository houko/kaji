// Package windowshot takes a picture of the window in front, for the app to put into a message.
package windowshot

import (
	"errors"
	"strings"
	"time"
)

// ErrNoWindow says that no window is in front that a picture can be taken of: there is none, or it keeps itself out of pictures.
var ErrNoWindow = errors.New("no window to take a picture of")

// Picture is a window as a PNG and the name of the app it belongs to.
type Picture struct {
	App string
	PNG []byte
}

// FileName names a picture taken at t after its app, so two pictures do not share a file.
func (p Picture) FileName(t time.Time) string {
	app := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:`, r) {
			return '-'
		}
		return r
	}, p.App))
	if app == "" {
		app = "Window"
	}
	return app + " " + t.Format("2006-01-02 15.04.05") + ".png"
}

// onScreen is a window the system shows.
type onScreen struct {
	number, pid, layer int
	app                string
	width, height      float64
	// private is a window that keeps its content out of pictures, as a password manager's does.
	private bool
}

// smallest is the shorter side of the smallest window that is one to a user, and not a tooltip, a status icon or a drag's picture.
const smallest = 60

// pick is the window in front among windows, which come front to back: the one of the app front, or of any app but own while own is in front, since the user then means the window behind it.
func pick(windows []onScreen, front, own int) (onScreen, error) {
	for _, w := range windows {
		if w.layer != 0 || w.width < smallest || w.height < smallest || w.pid == own {
			continue
		}
		if front != 0 && front != own && w.pid != front {
			continue
		}
		if w.private {
			return onScreen{}, ErrNoWindow
		}
		return w, nil
	}
	return onScreen{}, ErrNoWindow
}
