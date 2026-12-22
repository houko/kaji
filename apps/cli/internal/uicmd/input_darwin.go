//go:build darwin && !ios

package uicmd

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
)

// Physical virtual key codes from HIToolbox/Events.h. Text input uses Unicode separately.
var keys = map[string]uint16{
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11,
	"q": 12, "w": 13, "e": 14, "r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23,
	"=": 24, "9": 25, "7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31, "u": 32, "[": 33, "i": 34, "p": 35,
	"return": 36, "enter": 36, "l": 37, "j": 38, "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44,
	"n": 45, "m": 46, ".": 47, "tab": 48, "space": 49, "`": 50, "backspace": 51, "esc": 53, "escape": 53,
	"f5": 96, "f6": 97, "f7": 98, "f3": 99, "f8": 100, "f9": 101, "f11": 103, "f10": 109, "f12": 111,
	"home": 115, "pageup": 116, "delete": 117, "end": 119, "pagedown": 121, "f1": 122, "f2": 120, "f4": 118,
	"left": 123, "right": 124, "down": 125, "up": 126,
}

func modifiers(names string) (uint64, error) {
	if names == "" {
		return 0, nil
	}
	var flags uint64
	for _, m := range strings.Split(strings.ToLower(names), "+") {
		switch m {
		case "shift":
			flags |= 1 << 17
		case "ctrl", "control":
			flags |= 1 << 18
		case "alt", "option":
			flags |= 1 << 19
		case "cmd", "command":
			flags |= 1 << 20
		default:
			return 0, fmt.Errorf("unknown modifier %q", m)
		}
	}
	return flags, nil
}

type chord struct {
	code  uint16
	flags uint64
}

func parseChord(s string) (chord, error) {
	var c chord
	if i := strings.LastIndex(s, "+"); i >= 0 {
		if i == 0 {
			return c, errors.New("missing modifier")
		}
		flags, err := modifiers(s[:i])
		if err != nil {
			return c, err
		}
		c.flags = flags
		s = s[i+1:]
	}
	code, ok := keys[strings.ToLower(s)]
	if !ok {
		return c, fmt.Errorf("unknown key %q", s)
	}
	c.code = code
	return c, nil
}

func (a *api) send(w window, event id, flags uint64) error {
	if event == 0 {
		return errors.New("could not create input event")
	}
	defer a.release(event)
	a.flags(event, flags)
	a.post(int32(w.PID), event)
	return nil
}

func (a *api) key(w window, c chord, chars []uint16, hold time.Duration) error {
	for _, down := range []bool{true, false} {
		ev := a.keyboard(0, c.code, down)
		if ev != 0 && len(chars) > 0 {
			a.unicode(ev, len(chars), &chars[0])
		}
		if err := a.send(w, ev, c.flags); err != nil {
			return err
		}
		if down {
			time.Sleep(hold)
		}
	}
	return nil
}

func (a *api) hitWindow(system, root id, p point) bool {
	var hit, win id
	if a.hit(system, float32(p.X), float32(p.Y), &hit) != 0 || hit == 0 {
		return false
	}
	defer a.release(hit)
	if a.equal(hit, root) {
		return true
	}
	if a.attr(hit, str("AXWindow"), &win) != 0 || win == 0 {
		return false
	}
	defer a.release(win)
	return a.equal(win, root)
}

func (a *api) input(w window, root id, v element, op string, args []string, o options, active func() bool) error {
	focused := func() bool { return active() && (v.ref == 0 || a.boolean(v.ref, "AXFocused")) }
	switch op {
	case "key":
		chords := make([]chord, len(args))
		for i, s := range args {
			c, err := parseChord(s)
			if err != nil {
				return err
			}
			chords[i] = c
		}
		for _, c := range chords {
			if !focused() {
				return errors.New("Kaji lost keyboard focus")
			}
			if err := a.key(w, c, nil, o.hold); err != nil {
				return err
			}
			time.Sleep(45 * time.Millisecond)
		}
		return nil
	case "type":
		if v.ref != 0 && focused() && a.set(v.ref, str("AXSelectedText"), str(args[0])) == 0 {
			return nil
		}
		for _, r := range args[0] {
			if !focused() {
				return errors.New("Kaji lost keyboard focus")
			}
			if err := a.key(w, chord{}, utf16.Encode([]rune{r}), 0); err != nil {
				return err
			}
		}
		return nil
	}
	flags, err := modifiers(o.modifiers)
	if err != nil {
		return err
	}
	var p point
	if v.ref != 0 {
		b := v.Bounds
		x, y := b.X+b.Width/2, b.Y+b.Height/2
		if b.Width <= 0 || b.Height <= 0 || x < 0 || y < 0 || x >= w.Bounds.Width || y >= w.Bounds.Height {
			return errors.New("control center is not visible in this window")
		}
		p = point{w.Bounds.X + x, w.Bounds.Y + y}
	} else {
		if len(args) < 2 {
			return errors.New("supply X Y or a control selector")
		}
		p, err = w.Bounds.at(args[:2])
		if err != nil {
			return err
		}
	}
	// AppKit needs WindowServer routing for pointer events. Verify the actual hit window before posting, including during a drag.
	system := a.system()
	if system == 0 {
		return errors.New("cannot check pointer target")
	}
	defer a.release(system)
	post := func(ev id, pos point, up bool) error {
		if ev == 0 {
			return errors.New("cannot create pointer event")
		}
		defer a.release(ev)
		a.flags(ev, flags)
		if !active() || !a.hitWindow(system, root, pos) {
			if up {
				a.post(int32(w.PID), ev)
			}
			return errors.New("pointer target is obscured or Kaji lost focus")
		}
		a.postPointer(0, ev)
		return nil
	}
	mouse := func(kind, button uint32, pos point, count int) error {
		ev := a.mouse(0, kind, pos, button)
		if ev != 0 && count > 0 {
			a.integer(ev, 1, int64(count))
		}
		return post(ev, pos, kind == 2 || kind == 4 || kind == 26)
	}
	switch op {
	case "move":
		return mouse(5, 0, p, 0)
	case "scroll":
		if o.dx == 0 && o.dy == 0 || o.dx < -100000 || o.dx > 100000 || o.dy < -100000 || o.dy > 100000 {
			return errors.New("supply a nonzero --dx or --dy within 100000 pixels")
		}
		ev := a.wheel(0, 0, 2, int32(o.dy), int32(o.dx), 0)
		if ev != 0 {
			a.location(ev, p)
		}
		return post(ev, p, false)
	case "click":
		if o.count < 1 || o.count > 3 {
			return errors.New("count must be between 1 and 3")
		}
		var button, down uint32
		switch o.button {
		case "left":
			down = 1
		case "right":
			button, down = 1, 3
		case "middle":
			button, down = 2, 25
		default:
			return fmt.Errorf("unknown button %q", o.button)
		}
		for i := 1; i <= o.count; i++ {
			if err := mouse(down, button, p, i); err != nil {
				return err
			}
			time.Sleep(max(o.hold, 35*time.Millisecond))
			if err := mouse(down+1, button, p, i); err != nil {
				return err
			}
			time.Sleep(35 * time.Millisecond)
		}
		return nil
	case "drag":
		end, err := w.Bounds.at(args[2:])
		if err != nil {
			return err
		}
		if o.duration < 0 || o.duration > 30*time.Second {
			return errors.New("drag duration must be between 0 and 30s")
		}
		if err := mouse(1, 0, p, 1); err != nil {
			return err
		}
		n := max(2, int(o.duration/(16*time.Millisecond)))
		for i := 1; i <= n; i++ {
			time.Sleep(o.duration / time.Duration(n))
			t := float64(i) / float64(n)
			if err := mouse(6, 0, point{p.X + (end.X-p.X)*t, p.Y + (end.Y-p.Y)*t}, 1); err != nil {
				_ = mouse(2, 0, p, 1)
				return err
			}
		}
		return mouse(2, 0, end, 1)
	}
	return errors.New("unknown input operation")
}
