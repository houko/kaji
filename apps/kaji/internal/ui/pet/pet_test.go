//go:build !js && !ios && !android

package pet

import (
	"bytes"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"golang.org/x/image/webp"
)

// Every character has a sheet of every clip with as many frames as the clip plays, clear at the edges so that no neighbour shows through, and all of them together stay small.
func TestSheets(t *testing.T) {
	total := 0
	for _, who := range Characters {
		for _, c := range clips {
			data := sheet(who, c.name)
			total += len(data)
			img, err := webp.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s %s: %v", who, c.name, err)
			}
			size := img.Bounds().Size()
			if w, h := c.frames*int(width)*2, int(height)*2; size.X != w || size.Y != h {
				t.Fatalf("%s %s is %v, want %d by %d", who, c.name, size, w, h)
			}
			for f := range c.frames {
				for y := range size.Y {
					for _, x := range [...]int{f * int(width) * 2, (f+1)*int(width)*2 - 1} {
						if _, _, _, a := img.At(x, y).RGBA(); a > 0x0fff {
							t.Fatalf("%s %s: frame %d is painted up to its side at %d,%d", who, c.name, f, x, y)
						}
					}
				}
				if _, _, _, a := img.At((2*f+1)*int(width), int(height)*5/4).RGBA(); a < 0xf000 {
					t.Errorf("%s %s: nobody stands in frame %d", who, c.name, f)
				}
			}
		}
	}
	if total > 5<<20 {
		t.Errorf("the sheets take %d bytes", total)
	}
}

func TestClipPlays(t *testing.T) {
	c := clip{frames: 3, pace: time.Second, rest: time.Minute, loops: 2}
	at, loop := 0, 0
	for i, want := range []struct {
		at   int
		wait time.Duration
		more bool
	}{{1, time.Second, true}, {2, time.Second, true}, {0, time.Minute + time.Second, true}, {1, time.Second, true}, {2, time.Second, true}, {0, 0, false}} {
		var wait time.Duration
		var more bool
		at, loop, wait, more = c.after(at, loop)
		if at != want.at || wait != want.wait || more != want.more {
			t.Fatalf("step %d: frame %d for %v, more %v; want %+v", i, at, wait, more, want)
		}
	}
	for _, c := range clips {
		if c.still >= c.frames {
			t.Errorf("%s stands still on frame %d of %d", c.name, c.still, c.frames)
		}
	}
}

func TestPlace(t *testing.T) {
	screen := func(x, y, w, h core.Points, main bool) core.DisplayInfo {
		return core.DisplayInfo{Main: main, Frame: core.Bounds{Origin: core.Point{X: x, Y: y}, Size: core.Size{Width: w, Height: h}},
			VisibleFrame: core.Bounds{Origin: core.Point{X: x, Y: y + 30}, Size: core.Size{Width: w, Height: h - 100}}}
	}
	left, main := screen(-1000, 0, 1000, 800, false), screen(0, 0, 1440, 900, true)
	both := []core.DisplayInfo{left, main}
	for _, c := range []struct {
		name     string
		saved    state.PetPlace
		displays []core.DisplayInfo
		x, y     core.Points
	}{
		{"never moved: the main screen's bottom right corner", state.PetPlace{}, both, 1440 - width - 12, 830 - height},
		{"where it was let go", state.PetPlace{X: -500, Y: 200, Moved: true}, both, -500, 200},
		{"its screen went: onto the one left", state.PetPlace{X: -500, Y: 200, Moved: true}, both[1:], 0, 200},
		{"over the edge", state.PetPlace{X: 1400, Y: 880, Moved: true}, both, 1440 - width, 830 - height},
		{"on the menu bar", state.PetPlace{X: 700, Y: 0, Moved: true}, both, 700, 30},
	} {
		if got, ok := place(c.saved, c.displays); !ok || got.X != c.x || got.Y != c.y {
			t.Errorf("%s: %+v, %v; want %v,%v", c.name, got, ok, c.x, c.y)
		}
	}
	if _, ok := place(state.PetPlace{}, nil); ok {
		t.Error("placed the pet with no screen known")
	}
}

func TestDistance(t *testing.T) {
	f := core.WindowFrame{X: 1000, Y: 600, Move: true, Width: width, Height: height}
	for _, c := range []struct {
		x, y, want core.Points
		again      time.Duration
	}{{1085, 700, 0, 500 * time.Millisecond}, {960, 700, 40, 500 * time.Millisecond}, {910, 480, 150, 120 * time.Millisecond}, {400, 700, 600, 400 * time.Millisecond}, {1085, 5800, 5000, time.Second}} {
		d := distance(f, core.Point{X: c.x, Y: c.y})
		if d != c.want || lookAgain(d).Round(time.Millisecond) != c.again {
			t.Errorf("%v,%v is %v away, next look after %v; want %v, %v", c.x, c.y, d, lookAgain(d), c.want, c.again)
		}
	}
	if distance(core.WindowFrame{}, core.Point{X: 5}) != 0 {
		t.Error("a window whose place is unknown stops taking the pointer")
	}
}

func TestUnknownCharacter(t *testing.T) {
	if Character("../x") != "mira" || Character("ken") != "ken" {
		t.Error("a saved character with no art is not replaced")
	}
}
