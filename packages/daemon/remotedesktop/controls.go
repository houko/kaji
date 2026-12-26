package remotedesktop

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"time"
)

const (
	// controlsReadTime bounds how long one reading may take: an app that hangs answers no question in time.
	controlsReadTime = 5 * time.Second
	// controlsKeep is how long a session can operate the controls it read last.
	controlsKeep = 10 * time.Minute
	// maxControls is how many controls of a reading a session gets; a search narrows them.
	maxControls = 300
)

// Errors a session sees from the tools that work with controls.
var (
	ErrNoControls  = errors.New("the controls of apps can only be read on a Mac; use computer_screenshot and computer_click here")
	ErrControlGone = errors.New("this control is not there any more; read the controls again with computer_controls")
	errNotRead     = errors.New("no such control in the latest computer_controls of this session; read them first")
)

// App is a running app with a window.
type App struct {
	PID            int
	Name, BundleID string
}

// Control is a control of an app, such as a button or a text field, as the system describes it to assistive software.
type Control struct {
	// Role is what it is, in words: "button", "text field".
	Role, Name, Value string
	// Bounds are in the same coordinates as RemoteDisplay's.
	Bounds image.Rectangle
	// Depth counts the listed controls around it.
	Depth                       int
	Disabled, Focused, Selected bool
	// Editable is set for one that takes text.
	Editable bool
	// Actions are what it can do, "press" first when it is among them.
	Actions []string
	Ref     ControlRef
}

// ControlRef operates a control until it is released.
type ControlRef interface {
	Do(action string) error
	// SetText replaces its text.
	SetText(text string) error
	Release()
}

// ControlsBackend is a Backend that also reads the controls of apps.
type ControlsBackend interface {
	// Apps lists the running apps with a window, the one in front first.
	Apps() []App
	// Controls reads those in the focused window of app, or its menus. It returns what it has by until, at most limit that match, and whether there are more.
	Controls(app App, menus bool, match func(*Control) bool, limit int, until time.Time) (found []Control, more bool, err error)
}

// privateApps hold passwords or decide what other programs may do, so no session reads or operates their controls. The first ones are prompts that macOS shows for itself.
var privateApps = map[string]bool{
	"com.apple.securityagent": true, "com.apple.loginwindow": true, "com.apple.tccd": true, "com.apple.usernotificationcenter": true,
	"com.apple.accessibility.universalaccessauthwarn": true, "com.apple.security.pluginkit": true,
	"com.apple.systempreferences": true, "com.apple.passwords": true, "com.apple.keychainaccess": true,
	"com.1password.1password": true, "com.agilebits.onepassword7": true, "com.bitwarden.desktop": true, "com.lastpass.lastpass": true,
	"com.dashlane.dashlanephonefinal": true, "org.keepassxc.keepassxc": true, "me.proton.pass.electron": true, "in.sinew.enpass-desktop": true,
}

// private reports whether sessions stay out of a. Kaji is one of them: a session must not answer its own requests for permission.
func (a App) private() bool {
	id := strings.ToLower(a.BundleID)
	return privateApps[id] || id == "dev.yldm.kaji" || strings.HasPrefix(id, "dev.yldm.kaji.")
}

// ControlList is what a session reads. A control's number is its place in Controls, from 1 on.
type ControlList struct {
	App      App
	Controls []SeenControl
	// More is set when there are more than fit.
	More bool
}

// SeenControl is a control with the place to click it.
type SeenControl struct {
	Control
	// DisplayID, X and Y are its middle as a pixel of SessionScreenshot, when a display shows it.
	Visible bool
	// Primary is set on the primary display.
	Primary         bool
	DisplayID, X, Y int
}

// controlSet is what a session read last.
type controlSet struct {
	refs  []ControlRef
	timer *time.Timer
}

func (c *controlSet) release() {
	c.timer.Stop()
	for _, r := range c.refs {
		r.Release()
	}
}

// CanReadControls reports whether this computer has the tools that work with controls.
func (s *Service) CanReadControls() bool {
	_, ok := s.opts.Backend.(ControlsBackend)
	return ok
}

// admitControls checks a and starts or extends its session. The caller holds sessionMu.
func (s *Service) admitControls(a Controller) (ControlsBackend, error) {
	if err := s.sessionCheck(a); err != nil {
		return nil, err
	}
	b, ok := s.opts.Backend.(ControlsBackend)
	if !ok {
		return nil, ErrNoControls
	}
	if err := s.inputGranted(); err != nil {
		return nil, err
	}
	s.touchSession(a)
	return b, nil
}

// SessionControls reads the controls of an app for a session: those whose name, value or role contains search, of the app called name or of the one in front.
func (s *Service) SessionControls(a Controller, name, search string, menus bool) (ControlList, error) {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	b, err := s.admitControls(a)
	if err != nil {
		return ControlList{}, err
	}
	app, err := pickApp(b.Apps(), name)
	if err != nil {
		return ControlList{}, err
	}
	if app.private() {
		return ControlList{}, fmt.Errorf("%s is off limits for sessions; ask the user to do this step", app.Name)
	}
	search = strings.ToLower(strings.TrimSpace(search))
	match := func(c *Control) bool {
		return search == "" || strings.Contains(strings.ToLower(c.Name), search) || strings.Contains(strings.ToLower(c.Value), search) || strings.Contains(c.Role, search)
	}
	found, more, err := b.Controls(app, menus, match, maxControls, time.Now().Add(controlsReadTime))
	if err != nil {
		return ControlList{}, err
	}
	s.dropControls(a.ID)
	set := &controlSet{refs: make([]ControlRef, len(found))}
	out := ControlList{App: app, Controls: make([]SeenControl, len(found)), More: more}
	displays := s.opts.Backend.Displays()
	for i, c := range found {
		set.refs[i] = c.Ref
		seen := SeenControl{Control: c}
		middle := c.Bounds.Min.Add(c.Bounds.Size().Div(2))
		for _, d := range displays {
			if !c.Bounds.Empty() && middle.In(image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height)) {
				w, h := sessionShotSize(d)
				seen.Visible, seen.Primary, seen.DisplayID, seen.X, seen.Y = true, d.Primary, d.ID, (middle.X-d.X)*w/d.Width, (middle.Y-d.Y)*h/d.Height
				break
			}
		}
		out.Controls[i] = seen
	}
	set.timer = time.AfterFunc(controlsKeep, func() {
		s.sessionMu.Lock()
		defer s.sessionMu.Unlock()
		if s.controls[a.ID] == set {
			s.dropControls(a.ID)
		}
	})
	s.controls[a.ID] = set
	return out, nil
}

// SessionControlDo has control number of a session's last reading do action.
func (s *Service) SessionControlDo(a Controller, number int, action string) error {
	return s.withControl(a, number, func(c ControlRef) error { return c.Do(action) })
}

// SessionControlText replaces the text of control number of a session's last reading.
func (s *Service) SessionControlText(a Controller, number int, text string) error {
	return s.withControl(a, number, func(c ControlRef) error { return c.SetText(text) })
}

func (s *Service) withControl(a Controller, number int, do func(ControlRef) error) error {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if _, err := s.admitControls(a); err != nil {
		return err
	}
	set := s.controls[a.ID]
	if set == nil || number < 1 || number > len(set.refs) {
		return errNotRead
	}
	return do(set.refs[number-1])
}

// dropControls releases what session id read. The caller holds sessionMu.
func (s *Service) dropControls(id string) {
	if set := s.controls[id]; set != nil {
		set.release()
		delete(s.controls, id)
	}
}

// pickApp finds the app called name, by its bundle ID, its name or the start of its name, or the one in front without a name.
func pickApp(apps []App, name string) (App, error) {
	if len(apps) == 0 {
		return App{}, errors.New("no app has a window on this computer now")
	}
	if name = strings.TrimSpace(name); name == "" {
		return apps[0], nil
	}
	for _, same := range []func(App) bool{
		func(a App) bool { return strings.EqualFold(a.BundleID, name) || strings.EqualFold(a.Name, name) },
		func(a App) bool { return strings.HasPrefix(strings.ToLower(a.Name), strings.ToLower(name)) },
	} {
		if i := slices.IndexFunc(apps, same); i >= 0 {
			return apps[i], nil
		}
	}
	names := make([]string, len(apps))
	for i, a := range apps {
		names[i] = a.Name
	}
	return App{}, fmt.Errorf("no app called %q has a window; these have one: %s", name, strings.Join(names, ", "))
}
