//go:build darwin && !ios

package uicmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/packages/daemon/service"
)

type id = objc.ID

var sel = objc.RegisterName

func str(s string) id {
	return id(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), s)
}

func text(v id) string {
	if v == 0 {
		return ""
	}
	return objc.Send[string](v, sel("UTF8String"))
}

func field(d id, key string) id     { return d.Send(sel("objectForKey:"), str(key)) }
func number(d id, key string) int   { return int(objc.Send[int32](field(d, key), sel("intValue"))) }
func real(d id, key string) float64 { return objc.Send[float64](field(d, key), sel("doubleValue")) }

type api struct {
	release                             func(id)
	retain                              func(id) id
	equal                               func(id, id) bool
	typeID                              func(id) uintptr
	stringID, arrayID, boolID, numberID func() uintptr
	count                               func(id) int
	index                               func(id, int) id
	list                                func(uint32, uint32) id
	trusted, captureAllowed             func() bool
	application                         func(int32) id
	attr                                func(id, id, *id) int32
	attrs                               func(id, id, uint32, *id) int32
	actions                             func(id, *id) int32
	perform                             func(id, id) int32
	set                                 func(id, id, id) int32
	valueID                             func() uintptr
	value                               func(id, uint32, *point) bool
	makeValue                           func(uint32, *point) id
	makeRange                           func(uint32, *textRange) id
	keyboard                            func(id, uint16, bool) id
	unicode                             func(id, int, *uint16)
	mouse                               func(id, uint32, point, uint32) id
	wheel                               func(id, uint32, uint32, int32, int32, int32) id
	location                            func(id, point)
	flags                               func(id, uint64)
	integer                             func(id, uint32, int64)
	post                                func(int32, id)
	postPointer                         func(uint32, id)
	system                              func() id
	hit                                 func(id, float32, float32, *id) int32
}

// textRange mirrors CFRange.
type textRange struct{ Location, Length int64 }

// Load frameworks only for ui commands.
func (a *api) load() error {
	for _, name := range []string{"AppKit", "ApplicationServices", "CoreGraphics"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			return err
		}
	}
	for name, target := range map[string]any{
		"CFRelease": &a.release, "CFRetain": &a.retain, "CFGetTypeID": &a.typeID, "CFStringGetTypeID": &a.stringID,
		"CFArrayGetTypeID": &a.arrayID, "CFBooleanGetTypeID": &a.boolID, "CFNumberGetTypeID": &a.numberID,
		"CFArrayGetCount": &a.count, "CFArrayGetValueAtIndex": &a.index, "CFEqual": &a.equal,
		"CGWindowListCopyWindowInfo": &a.list, "AXIsProcessTrusted": &a.trusted, "CGPreflightScreenCaptureAccess": &a.captureAllowed,
		"AXUIElementCreateApplication": &a.application, "AXUIElementCopyAttributeValue": &a.attr,
		"AXUIElementCopyMultipleAttributeValues": &a.attrs, "AXUIElementCopyActionNames": &a.actions,
		"AXUIElementPerformAction": &a.perform, "AXUIElementSetAttributeValue": &a.set,
		"AXValueGetTypeID": &a.valueID, "AXValueGetValue": &a.value, "AXValueCreate": &a.makeValue,
		"CGEventCreateKeyboardEvent": &a.keyboard, "CGEventKeyboardSetUnicodeString": &a.unicode,
		"CGEventCreateMouseEvent": &a.mouse, "CGEventCreateScrollWheelEvent2": &a.wheel,
		"CGEventPost": &a.postPointer, "AXUIElementCreateSystemWide": &a.system, "AXUIElementCopyElementAtPosition": &a.hit,
		"CGEventSetLocation": &a.location, "CGEventSetFlags": &a.flags, "CGEventSetIntegerValueField": &a.integer, "CGEventPostToPid": &a.post,
	} {
		fn, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(target, fn)
		if name == "AXValueCreate" {
			purego.RegisterFunc(&a.makeRange, fn)
		}
	}
	return nil
}

type window struct {
	App     string `json:"app"`
	Channel string `json:"channel"`
	PID     int    `json:"pid"`
	Window  int    `json:"window"`
	Title   string `json:"title"`
	Bounds  bounds `json:"bounds"`
	// Panel marks a window that floats above the others without becoming the key window, such as the desktop pet.
	Panel bool `json:"panel,omitempty"`
	// Build is the app's, and Daemon that of the daemon it uses, nil when it does not answer.
	Build          daemoncmd.Build  `json:"build"`
	Daemon         *daemoncmd.Build `json:"daemon"`
	DaemonMismatch bool             `json:"daemonMismatch"`
	app            id
}

// kajiBundle accepts the main app and its separately installed variants, such as Kaji Studio (dev.yldm.kaji.studio.practice).
func kajiBundle(bundle string) bool {
	return bundle == "dev.yldm.kaji" || strings.HasPrefix(bundle, "dev.yldm.kaji.")
}

func (a *api) apps() map[int]id {
	running := id(objc.GetClass("NSWorkspace")).Send(sel("sharedWorkspace")).Send(sel("runningApplications"))
	owners := map[int]id{}
	for i := 0; i < a.count(running); i++ {
		app := a.index(running, i)
		if kajiBundle(text(app.Send(sel("bundleIdentifier")))) {
			owners[int(objc.Send[int32](app, sel("processIdentifier")))] = app
		}
	}
	return owners
}

// bundleInfo reads Info.plist itself. objectForInfoDictionaryKey: would return the localized name, which every variant inherits from the main app.
func bundleInfo(app id, key string) id {
	return field(id(objc.GetClass("NSBundle")).Send(sel("bundleWithURL:"), app.Send(sel("bundleURL"))).Send(sel("infoDictionary")), key)
}

// appName tells app variants apart; their executables and window titles are all called Kaji.
func appName(app id) string {
	if name := text(bundleInfo(app, "CFBundleDisplayName")); name != "" {
		return name
	}
	return text(app.Send(sel("localizedName")))
}

func appBundle(app id) string {
	return text(app.Send(sel("bundleURL")).Send(sel("path")))
}

// appInfo describes a running app, without its channel.
func appInfo(app id, pid int) App {
	bundle := appBundle(app)
	v := App{Name: appName(app), Bundle: bundle, CLI: bundleCLI(bundle), PID: pid}
	proc := process.Process{Pid: int32(pid)}
	if env, err := proc.Environ(); err == nil && len(env) > 0 {
		userHome, _ := os.UserHomeDir()
		v.Home, v.Daemon = envDaemon(env, userHome)
	} else if env := bundleInfo(app, "LSEnvironment"); env != 0 {
		// An app variant such as Kaji Studio names its home in Info.plist.
		v.Home = text(field(env, "KAJI_HOME"))
	}
	if own, err := v.home(); err == nil && v.Daemon == "" {
		if shown := service.ShownHome(own, pid); shown != own {
			v.Home = shown
		}
	}
	return v
}

// envDaemon reads from an app's environment its Kaji home, or "" for the default one below userHome, and the daemon URL it was started with.
func envDaemon(env []string, userHome string) (home, url string) {
	vars := map[string]string{}
	for _, kv := range env {
		key, value, _ := strings.Cut(kv, "=")
		vars[key] = strings.TrimSpace(value)
	}
	home = cmp.Or(vars["KAJI_HOME"], vars["PASEO_HOME"])
	if own := vars["HOME"]; home == "" && own != "" && filepath.Clean(own) != filepath.Clean(userHome) {
		home = filepath.Join(own, ".kaji")
	}
	return home, vars["KAJI_DAEMON_URL"]
}

// Apps returns the running desktop apps by process ID. The channel is left empty when one app runs and --channel is not set, because reading it starts a process.
func Apps() ([]App, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var a api
	if err := a.load(); err != nil {
		return nil, err
	}
	pool := id(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))
	apps := []App{}
	running := a.apps()
	for pid, app := range running {
		v := appInfo(app, pid)
		if cmdutil.FlagChannel != "" || len(running) > 1 {
			v.Channel = bundleBuild(appBundle(app)).Channel
		}
		apps = append(apps, v)
	}
	slices.SortFunc(apps, func(x, y App) int { return x.PID - y.PID })
	return apps, nil
}

// panelLayer is NSStatusWindowLevel, the level NSGo opens its panels at.
const panelLayer = 25

// Use the app's bundle identifier, never a user-supplied process name or arbitrary PID.
func (a *api) windows(o options) ([]window, error) {
	owners := a.apps()
	known := map[int][]int{}
	if !a.trusted() {
		known = appWindows(slices.Collect(maps.Keys(owners)))
	}
	list := a.list(0, 0)
	if list == 0 {
		return nil, errors.New("cannot enumerate desktop windows")
	}
	defer a.release(list)
	out := []window{}
	for i := 0; i < a.count(list); i++ {
		d := a.index(list, i)
		pid := number(d, "kCGWindowOwnerPID")
		if owners[pid] == 0 || o.pid != 0 && o.pid != pid {
			continue
		}
		layer := number(d, "kCGWindowLayer")
		if layer != 0 && layer != panelLayer {
			continue
		}
		frame := field(d, "kCGWindowBounds")
		b := bounds{real(frame, "X"), real(frame, "Y"), real(frame, "Width"), real(frame, "Height")}
		if b.Width <= 1 || b.Height <= 1 {
			continue
		}
		w := window{App: appName(owners[pid]), PID: pid, Window: number(d, "kCGWindowNumber"), Title: text(field(d, "kCGWindowName")), Bounds: b, app: owners[pid], Panel: layer == panelLayer}
		if o.window != 0 && o.window != w.Window {
			continue
		}
		// Without Accessibility the app itself says which windows are real, also those that are not on the screen.
		if numbers, ok := known[pid]; ok {
			if slices.Contains(numbers, w.Window) {
				out = append(out, w)
			}
			continue
		}
		// The menu bar icon is at the panels' level too, and only the accessibility tree tells them apart.
		if w.Panel && (!a.trusted() || number(d, "kCGWindowIsOnscreen") == 0) {
			continue
		}
		// WindowServer also reports off-screen menu bars, drag proxies and dismissed panels. Match real AX windows when available.
		if (w.Title == "" || w.Panel) && a.trusted() {
			app := a.application(int32(pid))
			if app == 0 {
				continue
			}
			root, err := a.root(app, w, false)
			a.release(app)
			if err != nil {
				continue
			}
			a.release(root)
		} else if w.Title == "" && number(d, "kCGWindowIsOnscreen") == 0 {
			continue
		}
		out = append(out, w)
	}
	return out, nil
}

// withBuild fills in the build of each window's app and keeps those of the wanted channel, or all when it is empty. Reading a build starts a process, so each app is read once.
func withBuild(wins []window, want string, read func(window) daemoncmd.Build) []window {
	builds := map[int]daemoncmd.Build{}
	out := []window{}
	for _, w := range wins {
		if _, ok := builds[w.PID]; !ok {
			builds[w.PID] = read(w)
		}
		w.Build = builds[w.PID]
		w.Channel = w.Build.Channel
		if want == "" || w.Channel == want {
			out = append(out, w)
		}
	}
	return out
}

// withDaemon fills in the daemon of each window's app, asking once for each app.
func withDaemon(wins []window, read func(window) *daemoncmd.Build) {
	daemons := map[int]*daemoncmd.Build{}
	for i := range wins {
		w := &wins[i]
		if _, ok := daemons[w.PID]; !ok {
			daemons[w.PID] = read(*w)
		}
		w.Daemon = daemons[w.PID]
		w.DaemonMismatch = w.Daemon != nil && w.Build.Differs(*w.Daemon)
	}
}

// appDaemon returns the build of the daemon that w's app uses, or nil when it does not answer in time.
func appDaemon(w window) *daemoncmd.Build { return appInfo(w.app, w.PID).daemonBuild() }

func (a App) daemonBuild() *daemoncmd.Build {
	home, err := a.home()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var b daemoncmd.Build
	var ok bool
	if a.Daemon != "" {
		b, ok = daemoncmd.URLBuild(ctx, home, a.Daemon)
	} else {
		b, ok = daemoncmd.HomeBuild(ctx, home)
	}
	if !ok {
		return nil
	}
	return &b
}

func (w window) String() string {
	title := w.Title
	if w.Panel {
		title = strings.TrimSpace(title + " [panel]")
	}
	line := fmt.Sprintf("pid=%d window=%d %.0fx%.0f %s (%s, %s)", w.PID, w.Window, w.Bounds.Width, w.Bounds.Height, title, w.App, w.Channel)
	switch {
	case w.Daemon == nil:
		return line + " daemon not reachable"
	case w.DaemonMismatch:
		return fmt.Sprintf("%s daemon %s differs from app %s", line, w.Daemon, w.Build)
	}
	return fmt.Sprintf("%s daemon %s", line, w.Daemon)
}

func selectWindow(wins []window, o options) (window, error) {
	var selected window
	for _, w := range wins {
		// A floating panel must not make the main window ambiguous, so it is taken only when named.
		if w.Panel && o.window != w.Window {
			continue
		}
		if o.pid != 0 && o.pid != w.PID || o.window != 0 && o.window != w.Window {
			continue
		}
		if selected.PID != 0 {
			return window{}, errors.New("multiple Kaji windows match, specify --window, --pid or --channel from kaji ui windows")
		}
		selected = w
	}
	if selected.PID == 0 {
		return window{}, errors.New("no matching Kaji window, run kaji ui windows")
	}
	return selected, nil
}

func run(op string, args []string, o options) (err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var a api
	if err := a.load(); err != nil {
		return err
	}
	pool := id(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))
	wins, err := a.windows(o)
	if err != nil {
		return err
	}
	if op == "windows" || cmdutil.FlagChannel != "" {
		wins = withBuild(wins, cmdutil.FlagChannel, func(w window) daemoncmd.Build { return bundleBuild(appBundle(w.app)) })
	}
	if op == "windows" {
		withDaemon(wins, appDaemon)
		cmdutil.PrintOutput(wins, func() {
			for _, w := range wins {
				fmt.Println(w)
			}
		})
		return nil
	}
	w, err := selectWindow(wins, o)
	if err != nil {
		return err
	}
	if op != "screenshot" && !a.trusted() {
		return handOver(w, op, args, o)
	}
	// Never broadcast arguments, selectors, file paths or error text. Only the fixed command name and state leave the CLI.
	if op != "tree" && op != "wait" {
		if op != "screenshot" {
			w.report(op, "running")
		}
		defer func() {
			if err != nil {
				w.report(op, "failed")
			} else {
				w.report(op, "done")
			}
		}()
	}
	if op == "screenshot" {
		return a.screenshot(w, args[0])
	}
	app := a.application(int32(w.PID))
	if app == 0 {
		return errors.New("cannot access Kaji application")
	}
	defer a.release(app)
	if op == "wait" && !o.targeted() {
		return errors.New("specify --name, --id, --role or --path")
	}
	// During a Space switch macOS can temporarily omit the window from AXWindows. Reading state must never steal focus.
	deadline := time.Now().Add(o.timeout)
	root, err := a.root(app, w, o.menu)
	if err != nil {
		if op == "tree" {
			deadline = time.Now().Add(500 * time.Millisecond)
		} else if op != "wait" {
			if o.menu || !objc.Send[bool](w.app, sel("activateWithOptions:"), uintptr(3)) {
				return err
			}
			// A Space switch can take a few seconds on a busy machine.
			deadline = time.Now().Add(5 * time.Second)
		}
		for err != nil && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
			root, err = a.root(app, w, o.menu)
		}
	}
	if err != nil {
		return err
	}
	defer a.release(root)
	if cmdutil.StructuredOutput() && op != "tree" && op != "wait" {
		defer func() {
			if err == nil {
				cmdutil.PrintOutput(map[string]any{"pid": w.PID, "window": w.Window, "action": op}, func() {})
			}
		}()
	}
	if op == "window" {
		return a.windowAction(root, args[0], o.frame)
	}
	var control element
	if o.targeted() || op == "tree" || op == "wait" || op == "action" || op == "set" {
		if len(args) > 0 && (op == "click" || op == "move" || op == "scroll") {
			return errors.New("use either a selector or coordinates")
		}
		if op != "tree" && !o.targeted() {
			return errors.New("specify --name, --id, --role or --path")
		}
		found, err := a.find(root, w, o, op == "wait", deadline)
		if err != nil {
			return err
		}
		defer func() {
			for _, v := range found {
				a.release(v.ref)
			}
		}()
		if op == "tree" || op == "wait" {
			cmdutil.PrintOutput(found, func() {
				for _, v := range found {
					fmt.Println(v.String())
				}
			})
			return nil
		}
		if len(found) != 1 {
			return fmt.Errorf("selector matched %d controls, expected one; inspect kaji ui tree", len(found))
		}
		control = found[0]
		if control.Disabled {
			return errors.New("control is disabled")
		}
	}
	if o.menu && (op != "action" && op != "click") {
		return errors.New("use action AXPress or click for menu items")
	}
	if op == "action" {
		return a.action(control, args[0])
	}
	if op == "set" {
		// AppKit reports an edit to the app only while the field is being edited. Without focus the text changes on screen alone.
		if slices.Contains([]string{"AXTextField", "AXTextArea", "AXComboBox"}, control.Role) {
			if _, err := a.focusControl(control.ref); err != nil {
				return err
			}
		}
		return a.setValue(control.ref, "AXValue", str(args[0]))
	}
	if op == "click" && control.ref != 0 && o.button == "left" && o.count == 1 && o.hold == 0 && o.modifiers == "" && control.supports("AXPress") {
		return a.action(control, "AXPress")
	}
	if o.menu {
		return errors.New("menu control does not support AXPress")
	}
	if err := a.activate(w, app, root); err != nil {
		return err
	}
	if control.ref != 0 && (op == "focus" || op == "type" || op == "key") {
		moved, err := a.focusControl(control.ref)
		if err != nil {
			return err
		}
		if moved && op == "type" {
			if err := a.caretToEnd(control.ref); err != nil {
				return err
			}
		}
	}
	if op == "focus" {
		return nil
	}
	return a.input(w, root, control, op, args, o, func() bool { return a.focused(app, root) })
}

func (w window) report(op, state string) {
	center := id(objc.GetClass("NSDistributedNotificationCenter")).Send(sel("defaultCenter"))
	name := str(fmt.Sprintf("dev.yldm.kaji.cli.%d", w.PID))
	payload := str(fmt.Sprintf("%d:%s:%s", w.Window, op, state))
	center.Send(sel("postNotificationName:object:userInfo:deliverImmediately:"), name, payload, id(0), true)
}

func (a *api) focused(app, root id) bool {
	var focused id
	if !a.boolean(app, "AXFrontmost") || a.attr(app, str("AXFocusedWindow"), &focused) != 0 || focused == 0 {
		return false
	}
	defer a.release(focused)
	return a.equal(focused, root)
}

func (a *api) activate(w window, app, root id) error {
	if !a.boolean(app, "AXFrontmost") {
		if !objc.Send[bool](w.app, sel("activateWithOptions:"), uintptr(3)) {
			return errors.New("cannot activate Kaji")
		}
	}
	a.perform(root, str("AXRaise"))
	for i := 0; i < 150; i++ {
		if a.focused(app, root) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("selected Kaji window did not become active")
}
