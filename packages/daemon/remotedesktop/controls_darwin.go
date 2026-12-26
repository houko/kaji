//go:build darwin && !ios

package remotedesktop

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/go-vgo/robotgo/darwin"
)

const (
	// Results of the Accessibility API.
	axInvalidElement, axCannotComplete, axUnsupportedAction = -25202, -25204, -25206
	// A window list of what is on the screen, without the desktop.
	cgOnScreenOnly, cgNoDesktop = 1 << 0, 1 << 4
	// maxControlNodes bounds the walk through an app that shows very much, as a table with all its rows.
	maxControlNodes = 6000
	maxControlDepth = 80
	// maxControlText cuts the text of a control, which can be a whole document.
	maxControlText = 200
	// lazyControls is how few controls make a window look like one of a browser engine that describes its pages only once asked to.
	lazyControls = 12
	lazyWait     = 700 * time.Millisecond
)

// controlAttrs are asked of each control in one question, in the order of the at constants.
var controlAttrs = [...]string{"AXRole", "AXSubrole", "AXTitle", "AXDescription", "AXPlaceholderValue", "AXValue", "AXEnabled", "AXFocused", "AXSelected", "AXPosition", "AXSize", "AXChildren"}

const (
	atRole = iota
	atSubrole
	atTitle
	atDescription
	atPlaceholder
	atValue
	atEnabled
	atFocused
	atSelected
	atPosition
	atSize
	atChildren
)

// axc is the part of the Accessibility API that reads and operates controls.
var axc struct {
	once    sync.Once
	ok      bool
	attrs   func(el, names uintptr, options uint32, out *uintptr) int32
	actions func(el uintptr, out *uintptr) int32
	perform func(el, action uintptr) int32
	retain  func(uintptr) uintptr
	count   func(uintptr) int
	index   func(uintptr, int) uintptr
	typeOf  func(uintptr) uintptr
	windows func(options, relative uint32) uintptr
	str     func(alloc uintptr, s string, encoding uint32) uintptr

	arrayType, stringType, boolType, numberType, valueType uintptr
	// names is the CFArray of controlAttrs.
	names                                         uintptr
	children, value, manual, menuBar, windowsAttr uintptr
	yes                                           uintptr
}

func loadControls() bool {
	if !loadAX() {
		return false
	}
	axc.once.Do(func() {
		as, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&axc.attrs, as, "AXUIElementCopyMultipleAttributeValues")
		purego.RegisterLibFunc(&axc.actions, as, "AXUIElementCopyActionNames")
		purego.RegisterLibFunc(&axc.perform, as, "AXUIElementPerformAction")
		purego.RegisterLibFunc(&axc.windows, as, "CGWindowListCopyWindowInfo")
		purego.RegisterLibFunc(&axc.retain, cf, "CFRetain")
		purego.RegisterLibFunc(&axc.count, cf, "CFArrayGetCount")
		purego.RegisterLibFunc(&axc.index, cf, "CFArrayGetValueAtIndex")
		purego.RegisterLibFunc(&axc.typeOf, cf, "CFGetTypeID")
		purego.RegisterLibFunc(&axc.str, cf, "CFStringCreateWithCString")
		for name, to := range map[string]*uintptr{"CFArrayGetTypeID": &axc.arrayType, "CFStringGetTypeID": &axc.stringType, "CFBooleanGetTypeID": &axc.boolType, "CFNumberGetTypeID": &axc.numberType} {
			var typeID func() uintptr
			purego.RegisterLibFunc(&typeID, cf, name)
			*to = typeID()
		}
		var valueType func() uintptr
		purego.RegisterLibFunc(&valueType, as, "AXValueGetTypeID")
		axc.valueType = valueType()
		for name, to := range map[string]*uintptr{"AXChildren": &axc.children, "AXValue": &axc.value, "AXManualAccessibility": &axc.manual, "AXMenuBar": &axc.menuBar, "AXWindows": &axc.windowsAttr} {
			*to = axc.str(0, name, cfUTF8)
		}
		// The strings live as long as the array, so it needs no callbacks that retain them.
		var array func(alloc uintptr, values *uintptr, n int, callbacks uintptr) uintptr
		purego.RegisterLibFunc(&array, cf, "CFArrayCreate")
		names := make([]uintptr, len(controlAttrs))
		for i, name := range controlAttrs {
			names[i] = axc.str(0, name, cfUTF8)
		}
		axc.names = array(0, &names[0], len(names), 0)
		yes, err := purego.Dlsym(cf, "kCFBooleanTrue")
		if err != nil {
			return
		}
		axc.yes = **(**uintptr)(unsafe.Pointer(&yes))
		axc.ok = true
	})
	return axc.ok
}

// pooled runs fn with a pool for the objects that Objective-C hands out.
func pooled(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	fn()
}

// cfText reads a string, a number or a boolean, "" for anything else.
func cfText(v uintptr) string {
	if v == 0 {
		return ""
	}
	obj := objc.ID(v)
	switch axc.typeOf(v) {
	case axc.stringType:
	case axc.numberType, axc.boolType:
		obj = obj.Send(objc.RegisterName("stringValue"))
	default:
		return ""
	}
	if obj == 0 {
		return ""
	}
	return objc.Send[string](obj, objc.RegisterName("UTF8String"))
}

func (*macBackend) Apps() []App {
	if !loadControls() {
		return nil
	}
	var apps []App
	pooled(func() {
		_, _, front := darwin.GetActiveApp()
		list := axc.windows(cgOnScreenOnly|cgNoDesktop, 0)
		if list == 0 {
			return
		}
		defer ax.release(list)
		running := objc.ID(objc.GetClass("NSRunningApplication"))
		text := func(v objc.ID) string {
			if v == 0 {
				return ""
			}
			return objc.Send[string](v, objc.RegisterName("UTF8String"))
		}
		key := func(name string) objc.ID {
			return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), name)
		}
		add := func(pid int) {
			if pid <= 0 || slices.ContainsFunc(apps, func(a App) bool { return a.PID == pid }) {
				return
			}
			app := running.Send(objc.RegisterName("runningApplicationWithProcessIdentifier:"), int32(pid))
			if app == 0 {
				return
			}
			apps = append(apps, App{PID: pid, Name: text(app.Send(objc.RegisterName("localizedName"))), BundleID: text(app.Send(objc.RegisterName("bundleIdentifier")))})
		}
		add(front)
		for i := range axc.count(list) {
			info := objc.ID(axc.index(list, i))
			number := func(name string) int {
				return int(objc.Send[int32](info.Send(objc.RegisterName("objectForKey:"), key(name)), objc.RegisterName("intValue")))
			}
			// The menu bar, the Dock and what floats over all windows are on other layers.
			if number("kCGWindowLayer") == 0 {
				add(number("kCGWindowOwnerPID"))
			}
		}
	})
	return apps
}

func (*macBackend) Controls(app App, menus bool, match func(*Control) bool, limit int, until time.Time) (found []Control, more bool, err error) {
	if !loadControls() {
		return nil, false, ErrNoControls
	}
	pooled(func() {
		el := ax.app(int32(app.PID))
		if el == 0 {
			err = fmt.Errorf("cannot reach %s", app.Name)
			return
		}
		defer ax.release(el)
		ax.timeout(el, axTimeout)
		root := controlsRoot(el, menus)
		if root == 0 {
			if err = fmt.Errorf("%s has no window that can be read", app.Name); menus {
				err = fmt.Errorf("%s has no menu bar that can be read", app.Name)
			}
			return
		}
		defer ax.release(root)
		walk := controlWalk{menus: menus, match: match, limit: limit, until: until}
		walk.visit(root, 0, 0)
		if !menus && walk.listed <= lazyControls && ax.set(el, axc.manual, axc.yes) == 0 {
			// An app made with a browser engine: it takes a moment to describe its page.
			time.Sleep(lazyWait)
			walk.release()
			walk = controlWalk{match: match, limit: limit, until: until}
			walk.visit(root, 0, 0)
		}
		found, more = walk.found, walk.more
	})
	return found, more, err
}

// controlsRoot is the menu bar of an app or its focused window, which the caller releases.
func controlsRoot(app uintptr, menus bool) uintptr {
	var el uintptr
	if menus {
		if ax.get(app, axc.menuBar, &el) != 0 {
			return 0
		}
		return el
	}
	for _, attr := range []uintptr{ax.focused, ax.main} {
		if ax.get(app, attr, &el) == 0 && el != 0 {
			return el
		}
	}
	var list uintptr
	if ax.get(app, axc.windowsAttr, &list) != 0 || list == 0 {
		return 0
	}
	defer ax.release(list)
	if axc.typeOf(list) != axc.arrayType || axc.count(list) == 0 {
		return 0
	}
	return axc.retain(axc.index(list, 0))
}

type controlWalk struct {
	menus bool
	match func(*Control) bool
	limit int
	until time.Time

	visited int
	// listed counts the controls worth a line, whether they match or not.
	listed int
	found  []Control
	more   bool
}

func (w *controlWalk) release() {
	for _, c := range w.found {
		c.Ref.Release()
	}
}

// visit reads el and what is in it. depth is how deep it is, and shown how many listed controls are around it.
func (w *controlWalk) visit(el uintptr, depth, shown int) {
	if w.more {
		return
	}
	if w.visited++; w.visited > maxControlNodes || depth > maxControlDepth || time.Now().After(w.until) {
		w.more = true
		return
	}
	ax.timeout(el, axTimeout)
	var attrs uintptr
	if axc.attrs(el, axc.names, 0, &attrs) != 0 || attrs == 0 {
		return
	}
	defer ax.release(attrs)
	if axc.count(attrs) != len(controlAttrs) {
		return
	}
	at := func(i int) uintptr { return axc.index(attrs, i) }
	c, role := readControl(at)
	if role != "AXStaticText" && role != "AXWindow" && (role != "AXGroup" || c.Name != "") {
		c.Actions = controlActions(el)
	}
	if role != "AXWindow" && role != "AXMenuBar" && (c.Name != "" || c.Value != "" || c.Editable || slices.Contains(c.Actions, "press")) {
		w.listed++
		c.Depth = shown
		shown++
		if w.match(&c) {
			if len(w.found) == w.limit {
				w.more = true
				return
			}
			c.Ref = &macControl{el: axc.retain(el), actions: c.Actions, editable: c.Editable}
			w.found = append(w.found, c)
		}
	}
	children := at(atChildren)
	if axc.typeOf(children) != axc.arrayType {
		return
	}
	for i := range axc.count(children) {
		w.visit(axc.index(children, i), depth+1, shown)
	}
}

// readControl makes a Control of the answers to controlAttrs, without its actions, and returns its role as the system calls it.
func readControl(at func(int) uintptr) (Control, string) {
	role, subrole := cfText(at(atRole)), cfText(at(atSubrole))
	is := func(i int, want bool) bool { return axc.typeOf(at(i)) == axc.boolType && ax.truth(at(i)) == want }
	c := Control{Role: roleWords(role), Disabled: is(atEnabled, false), Focused: is(atFocused, true), Selected: is(atSelected, true)}
	for _, i := range []int{atTitle, atDescription, atPlaceholder} {
		if c.Name = cutText(cfText(at(i))); c.Name != "" {
			break
		}
	}
	switch role {
	case "AXTextField", "AXTextArea", "AXComboBox":
		c.Editable = true
	}
	if subrole == "AXSecureTextField" || role == "AXSecureTextField" {
		c.Role = "password field"
	} else if c.Value = cutText(cfText(at(atValue))); role == "AXStaticText" && c.Name == "" {
		c.Name, c.Value = c.Value, ""
	}
	pos, size := new(cgPoint), new(cgSize)
	read := func(i int, kind uint32, out unsafe.Pointer) bool {
		return axc.typeOf(at(i)) == axc.valueType && ax.read(at(i), kind, out)
	}
	if read(atPosition, axPoint, unsafe.Pointer(pos)) && read(atSize, axSize, unsafe.Pointer(size)) {
		c.Bounds = image.Rect(int(pos.X), int(pos.Y), int(pos.X+size.Width), int(pos.Y+size.Height))
	}
	return c, role
}

// controlActions are what a control can do, in words, "press" first. What only moves the focus or scrolls is left out.
func controlActions(el uintptr) []string {
	var list uintptr
	if axc.actions(el, &list) != 0 || list == 0 {
		return nil
	}
	defer ax.release(list)
	var out []string
	for i := range axc.count(list) {
		name := cfText(axc.index(list, i))
		switch {
		case name == "AXPress":
			out = slices.Insert(out, 0, "press")
		case name == "AXScrollToVisible" || name == "AXRaise" || !strings.HasPrefix(name, "AX"):
		default:
			out = append(out, roleWords(name))
		}
	}
	return out
}

// roleWords turns "AXPopUpButton" into "pop up button".
func roleWords(name string) string {
	var b strings.Builder
	for i, r := range strings.TrimPrefix(name, "AX") {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteByte(' ')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// actionName is the other way round: "show menu" is "AXShowMenu".
func actionName(words string) string {
	var b strings.Builder
	b.WriteString("AX")
	for word := range strings.FieldsSeq(words) {
		b.WriteString(strings.ToUpper(word[:1]))
		b.WriteString(word[1:])
	}
	return b.String()
}

// cutText is one line of at most maxControlText characters.
func cutText(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s[:min(len(s), 8*maxControlText)], "")), " ")
	if runes := []rune(s); len(runes) > maxControlText {
		s = string(runes[:maxControlText]) + "…"
	}
	return s
}

// macControl is a control of another app, held until it is released.
type macControl struct {
	el       uintptr
	actions  []string
	editable bool
}

func (c *macControl) Release() { ax.release(c.el) }

func (c *macControl) Do(action string) error {
	if !slices.Contains(c.actions, action) {
		if len(c.actions) == 0 {
			return errors.New("this control has no actions; click it with computer_click")
		}
		return fmt.Errorf("this control cannot %s, only: %s", action, strings.Join(c.actions, ", "))
	}
	name := axc.str(0, actionName(action), cfUTF8)
	defer ax.release(name)
	return controlError(axc.perform(c.el, name))
}

func (c *macControl) SetText(text string) error {
	if !c.editable {
		return errors.New("this control takes no text")
	}
	ax.timeout(c.el, axTimeout)
	value := axc.str(0, strings.ReplaceAll(text, "\x00", ""), cfUTF8)
	if value == 0 {
		return errors.New("the text is not valid")
	}
	defer ax.release(value)
	if err := controlError(ax.set(c.el, axc.value, value)); err != nil {
		return err
	}
	// Pages may keep their own text and drop what is set from outside.
	var now uintptr
	if code := ax.get(c.el, axc.value, &now); code != 0 || now == 0 {
		return controlError(code)
	}
	defer ax.release(now)
	if axc.typeOf(now) == axc.stringType && text != "" && objc.Send[uint](objc.ID(now), objc.RegisterName("length")) == 0 {
		return errors.New("the app did not take the text; click the field and use computer_type")
	}
	return nil
}

func controlError(code int32) error {
	switch code {
	case 0:
		return nil
	case axInvalidElement:
		return ErrControlGone
	case axCannotComplete:
		return errors.New("the app did not answer in time, which also happens when it opens a dialog; look before you try again")
	case axUnsupportedAction:
		return errors.New("the app does not support this")
	}
	return fmt.Errorf("the app refused it (accessibility error %d)", code)
}
