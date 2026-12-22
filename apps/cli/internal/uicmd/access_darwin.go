//go:build darwin && !ios

package uicmd

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ebitengine/purego/objc"
)

type element struct {
	Path     string   `json:"path"`
	Role     string   `json:"role"`
	ID       string   `json:"id,omitempty"`
	Name     string   `json:"name,omitempty"`
	Value    string   `json:"value,omitempty"`
	Bounds   bounds   `json:"bounds"`
	Focused  bool     `json:"focused,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
	Selected bool     `json:"selected,omitempty"`
	Expanded bool     `json:"expanded,omitempty"`
	Actions  []string `json:"actions,omitempty"`
	ref      id
}

func (v element) String() string {
	b := v.Bounds
	line := fmt.Sprintf("%s %s %q [%.0f,%.0f %.0fx%.0f]", v.Path, v.Role, v.Name, b.X, b.Y, b.Width, b.Height)
	if v.ID != "" {
		line += " id=" + strconv.Quote(v.ID)
	}
	if v.Value != "" {
		line += " value=" + strconv.Quote(v.Value)
	}
	if v.Focused {
		line += " focused"
	}
	if v.Disabled {
		line += " disabled"
	}
	if v.Selected {
		line += " selected"
	}
	if v.Expanded {
		line += " expanded"
	}
	if len(v.Actions) > 0 {
		line += " " + strings.Join(v.Actions, ",")
	}
	return line
}

func (v element) supports(name string) bool { return slices.Contains(v.Actions, name) }
func (a *api) boolean(ref id, key string) bool {
	var value id
	if a.attr(ref, str(key), &value) != 0 || value == 0 {
		return false
	}
	defer a.release(value)
	return a.typeID(value) == a.boolID() && objc.Send[bool](value, sel("boolValue"))
}

func (a *api) pair(v id, kind uint32) point {
	var p point
	if v != 0 && a.typeID(v) == a.valueID() {
		a.value(v, kind, &p)
	}
	return p
}

func (a *api) root(app id, w window, menu bool) (id, error) {
	var list id
	if menu {
		if a.attr(app, str("AXMenuBar"), &list) != 0 || list == 0 {
			return 0, errors.New("Kaji has no accessible menu bar")
		}
		return list, nil
	}
	if a.attr(app, str("AXWindows"), &list) != 0 || list == 0 {
		return 0, errors.New("cannot read Kaji windows via Accessibility")
	}
	defer a.release(list)
	var match id
	for i := 0; i < a.count(list); i++ {
		win := a.index(list, i)
		if !a.sameFrame(win, w.Bounds) {
			continue
		}
		if match != 0 {
			return 0, errors.New("ambiguous window geometry, move one Kaji window first")
		}
		match = win
	}
	if match != 0 {
		return a.retain(match), nil
	}
	// AXWindows leaves out windows on another Space, while the main and focused window stay readable there.
	for _, key := range []string{"AXMainWindow", "AXFocusedWindow"} {
		var win id
		if a.attr(app, str(key), &win) != 0 || win == 0 {
			continue
		}
		if a.sameFrame(win, w.Bounds) {
			return win, nil
		}
		a.release(win)
	}
	return 0, errors.New("Kaji window moved, closed or is switching Spaces; check kaji ui windows and retry")
}

func (a *api) sameFrame(win id, b bounds) bool {
	var p, s id
	if a.attr(win, str("AXPosition"), &p) != 0 || p == 0 {
		return false
	}
	pos := a.pair(p, 1)
	a.release(p)
	if a.attr(win, str("AXSize"), &s) != 0 || s == 0 {
		return false
	}
	size := a.pair(s, 2)
	a.release(s)
	return math.Abs(pos.X-b.X) <= 1 && math.Abs(pos.Y-b.Y) <= 1 && math.Abs(size.X-b.Width) <= 1 && math.Abs(size.Y-b.Height) <= 1
}

// focusControl moves keyboard focus to a control and reports whether it had to move.
func (a *api) focusControl(ref id) (bool, error) {
	if a.boolean(ref, "AXFocused") {
		return false, nil
	}
	if err := a.setValue(ref, "AXFocused", id(objc.GetClass("NSNumber")).Send(sel("numberWithBool:"), true)); err != nil {
		return false, err
	}
	for i := 0; i < 20; i++ {
		if a.boolean(ref, "AXFocused") {
			return true, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false, errors.New("target control did not accept keyboard focus")
}

// caretToEnd drops the selection a text field makes of its whole content when it gains focus, so typing appends.
func (a *api) caretToEnd(ref id) error {
	var length id
	if a.attr(ref, str("AXNumberOfCharacters"), &length) != 0 || length == 0 {
		return nil
	}
	end := textRange{Location: objc.Send[int64](length, sel("longLongValue"))}
	a.release(length)
	val := a.makeRange(4, &end)
	if val == 0 {
		return errors.New("cannot create text range")
	}
	defer a.release(val)
	return a.setValue(ref, "AXSelectedTextRange", val)
}

func (a *api) stringValue(v id) string {
	if v == 0 {
		return ""
	}
	switch a.typeID(v) {
	case a.stringID():
		return text(v)
	case a.numberID(), a.boolID():
		return text(v.Send(sel("stringValue")))
	}
	return ""
}

func (a *api) find(root id, w window, o options, wait bool, deadline time.Time) ([]element, error) {
	for {
		pool := id(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
		found, err := a.scan(root, w, o)
		pool.Send(sel("drain"))
		if !wait || err == nil && (len(found) > 0) != o.gone {
			return found, err
		}
		for _, v := range found {
			a.release(v.ref)
		}
		if time.Now().After(deadline) {
			if err != nil {
				return nil, fmt.Errorf("timed out reading control state: %w", err)
			}
			return nil, errors.New("timed out waiting for control")
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// Batch attributes into one cross-process query per element. Keep only matched references alive after traversal.
func (a *api) scan(root id, w window, o options) ([]element, error) {
	keys := id(objc.GetClass("NSMutableArray")).Send(sel("array"))
	names := []string{"AXRole", "AXSubrole", "AXTitle", "AXDescription", "AXIdentifier", "AXPlaceholderValue", "AXEnabled", "AXFocused", "AXPosition", "AXSize", "AXChildren", "AXSelected", "AXExpanded"}
	for _, name := range names {
		keys.Send(sel("addObject:"), str(name))
	}
	out := []element{}
	visited := 0
	var walk func(id, string, int) error
	walk = func(ref id, path string, depth int) error {
		if o.path != "" && o.path != path && !strings.HasPrefix(o.path, path+".") {
			return nil
		}
		visited++
		if depth > 100 || visited > 10000 {
			return errors.New("control tree is too large, narrow the search with --path")
		}
		var attrs id
		if code := a.attrs(ref, keys, 0, &attrs); code != 0 || attrs == 0 {
			if depth == 0 || o.gone {
				return fmt.Errorf("cannot read accessibility attributes (AX error %d)", code)
			}
			return nil
		}
		defer a.release(attrs)
		if a.count(attrs) != len(names) {
			return errors.New("incomplete accessibility response")
		}
		at := func(i int) id { return a.index(attrs, i) }
		role, sub := a.stringValue(at(0)), a.stringValue(at(1))
		name := a.stringValue(at(2))
		if name == "" {
			name = a.stringValue(at(3))
		}
		if name == "" {
			name = a.stringValue(at(5))
		}
		identifier := a.stringValue(at(4))
		if (o.id == "" || o.id == identifier) && (o.name == "" || o.name == name) && (o.role == "" || o.role == role) && (o.path == "" || o.path == path) {
			p, size := a.pair(at(8), 1), a.pair(at(9), 2)
			el := element{ref: a.retain(ref), Path: path, Role: role, Name: name, ID: identifier, Bounds: bounds{p.X - w.Bounds.X, p.Y - w.Bounds.Y, size.X, size.Y}}
			flag := func(i int, want bool) bool {
				return a.typeID(at(i)) == a.boolID() && objc.Send[bool](at(i), sel("boolValue")) == want
			}
			el.Disabled, el.Focused, el.Selected, el.Expanded = flag(6, false), flag(7, true), flag(11, true), flag(12, true)
			var val id
			if o.values && sub != "AXSecureTextField" && role != "AXSecureTextField" && a.attr(ref, str("AXValue"), &val) == 0 && val != 0 {
				el.Value = a.stringValue(val)
				a.release(val)
			}
			var actions id
			if a.actions(ref, &actions) == 0 && actions != 0 {
				for i := 0; i < a.count(actions); i++ {
					el.Actions = append(el.Actions, a.stringValue(a.index(actions, i)))
				}
				a.release(actions)
			}
			out = append(out, el)
		}
		children := at(10)
		if a.typeID(children) == a.arrayID() && o.path != path {
			for i := 0; i < a.count(children); i++ {
				if err := walk(a.index(children, i), path+"."+strconv.Itoa(i), depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root, "0", 0); err != nil {
		for _, v := range out {
			a.release(v.ref)
		}
		return nil, err
	}
	return out, nil
}

func (a *api) action(v element, name string) error {
	if !v.supports(name) {
		return fmt.Errorf("%s does not support %q", v.Role, name)
	}
	if code := a.perform(v.ref, str(name)); code != 0 {
		return fmt.Errorf("%s failed (AX error %d)", name, code)
	}
	return nil
}

func (a *api) setValue(ref id, key string, value id) error {
	if code := a.set(ref, str(key), value); code != 0 {
		return fmt.Errorf("cannot set %s (AX error %d)", key, code)
	}
	return nil
}

func (a *api) windowAction(root id, action string, frame point) error {
	switch action {
	case "move", "resize":
		key, kind := "AXPosition", uint32(1)
		if action == "resize" {
			key, kind = "AXSize", 2
		}
		val := a.makeValue(kind, &frame)
		if val == 0 {
			return errors.New("cannot create window geometry")
		}
		defer a.release(val)
		return a.setValue(root, key, val)
	case "minimize", "restore", "fullscreen", "exit-fullscreen":
		key := "AXMinimized"
		if action == "fullscreen" || action == "exit-fullscreen" {
			key = "AXFullScreen"
		}
		on := action == "minimize" || action == "fullscreen"
		return a.setValue(root, key, id(objc.GetClass("NSNumber")).Send(sel("numberWithBool:"), on))
	case "zoom", "close":
		key := "AXZoomButton"
		if action == "close" {
			key = "AXCloseButton"
		}
		var button id
		if a.attr(root, str(key), &button) != 0 || button == 0 {
			return fmt.Errorf("window does not expose %s", key)
		}
		defer a.release(button)
		if code := a.perform(button, str("AXPress")); code != 0 {
			return fmt.Errorf("cannot %s window (AX error %d)", action, code)
		}
		return nil
	}
	return errors.New("unknown window action")
}
