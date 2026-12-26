package windowshot

import (
	"errors"
	"testing"
	"time"
)

func TestPick(t *testing.T) {
	const own, safari, notes, vault = 1, 2, 3, 4
	menu := onScreen{number: 10, pid: safari, layer: 25, width: 900, height: 900}
	tip := onScreen{number: 11, pid: safari, width: 200, height: 20}
	kaji := onScreen{number: 12, pid: own, width: 900, height: 700}
	page := onScreen{number: 13, pid: safari, width: 900, height: 700}
	older := onScreen{number: 14, pid: safari, width: 900, height: 700}
	note := onScreen{number: 15, pid: notes, width: 300, height: 200}
	secret := onScreen{number: 16, pid: vault, width: 400, height: 400, private: true}
	for name, c := range map[string]struct {
		windows []onScreen
		front   int
		want    int
	}{
		"the front window of the app in front":            {[]onScreen{menu, tip, page, older, note}, safari, 13},
		"the app in front, though another floats over it": {[]onScreen{note, page}, safari, 13},
		"the window behind Kaji":                          {[]onScreen{kaji, note, page}, own, 15},
		"an app in front that is not known":               {[]onScreen{kaji, page, note}, 0, 13},
		"an app in front without a window":                {[]onScreen{page}, notes, 0},
		"a window that keeps out of pictures":             {[]onScreen{secret, page}, vault, 0},
		"only Kaji":                                       {[]onScreen{kaji}, own, 0},
	} {
		got, err := pick(c.windows, c.front, own)
		if got.number != c.want || (c.want == 0) != errors.Is(err, ErrNoWindow) {
			t.Errorf("%s: window %d (%v), want %d", name, got.number, err, c.want)
		}
	}
}

func TestFileName(t *testing.T) {
	at := time.Date(2026, 12, 26, 9, 5, 3, 0, time.UTC)
	for app, want := range map[string]string{
		"Safari":     "Safari 2026-12-26 09.05.03.png",
		"AC/DC: Pro": "AC-DC- Pro 2026-12-26 09.05.03.png",
		"":           "Window 2026-12-26 09.05.03.png",
	} {
		if got := (Picture{App: app}).FileName(at); got != want {
			t.Errorf("FileName of %q = %q, want %q", app, got, want)
		}
	}
}
