package protocol

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// The Kaji desktop app takes pictures of its own window for the CLI: the app registers its window with the daemon of its computer, `kaji ui screenshot` asks the daemon, and the daemon passes the request to the app and its answer back. The app needs no permission of the system for its own window, and the CLI no desktop session, so this also works over SSH. Daemons that answer these requests advertise ServerFeatures.UICapture.
const (
	MsgUIHostRegisterReq  = "ui.host.register.request"
	MsgUIHostRegisterResp = "ui.host.register.response"
	MsgUICaptureReq       = "ui.capture.request"
	MsgUICaptureResp      = "ui.capture.response"
	// MsgUICaptureExecuteEvent carries a UICaptureCommand to the app, which answers it with MsgUICaptureResultReq.
	MsgUICaptureExecuteEvent = "ui.capture.execute.request"
	MsgUICaptureResultReq    = "ui.capture.execute.response"
	MsgUICaptureResultResp   = "ui.capture.execute.ack"
)

// UICaptureMaxBytes caps the PNG of a UICapture: as base64 it must stay below MaxOutboundBufferBytes, over which the daemon closes the connection.
const UICaptureMaxBytes = 5 << 20

// UICaptureMaxWaitMs is the longest UICaptureRequest.WaitMs.
const UICaptureMaxWaitMs = 10_000

// The views UICaptureRequest.View names.
const (
	UIViewHome        = "home"
	UIViewSessions    = "sessions"    // the sidebar and the open session
	UIViewSwarm       = "swarm"       // the fleet, where the workers of a swarm are lanes
	UIViewStatus      = "status"      // the state of every computer, in Settings
	UIViewStudio      = "studio"      // the office
	UIViewBots        = "bots"        // the bots and their groups
	UIViewProjects    = "projects"    // the projects
	UIViewAutomations = "automations" // the schedules and workflows
	UIViewSettings    = "settings"    // the section of Settings that was open last
)

// UIViews lists the views in the order the CLI shows them.
var UIViews = []string{UIViewHome, UIViewSessions, UIViewSwarm, UIViewStatus, UIViewStudio, UIViewBots, UIViewProjects, UIViewAutomations, UIViewSettings}

// UIHostRegistration says that the client is a desktop app that can take pictures of its window.
type UIHostRegistration struct {
	PID        int    `json:"pid"`
	Name       string `json:"name"`
	AppVersion string `json:"appVersion,omitempty"`
}

// UIRegion is a part of a window in points from its top left, independent of the scale of the display.
type UIRegion struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// UICaptureRequest asks for a picture of the window of a desktop app on the daemon's computer.
type UICaptureRequest struct {
	// PID chooses the app when several are connected, 0 takes the only one.
	PID int `json:"pid,omitempty"`
	// View is one of UIViews, which the app shows for the picture before it goes back, or "" for what it shows now.
	View string `json:"view,omitempty"`
	// Region limits the picture to a part of the window, nil means all of it.
	Region *UIRegion `json:"region,omitempty"`
	// WaitMs is how long the window gets to load before the picture, up to UICaptureMaxWaitMs. 0 leaves it to the app.
	WaitMs int `json:"waitMs,omitempty"`
}

// Validate reports what is wrong with a request, whatever the window.
func (r UICaptureRequest) Validate() error {
	if r.PID < 0 {
		return errors.New("invalid process ID")
	}
	if r.View != "" && !slices.Contains(UIViews, r.View) {
		return fmt.Errorf("unknown view %q, choose one of %s", r.View, strings.Join(UIViews, ", "))
	}
	if r.WaitMs < 0 || r.WaitMs > UICaptureMaxWaitMs {
		return fmt.Errorf("the wait must be between 0 and %d seconds", UICaptureMaxWaitMs/1000)
	}
	if g := r.Region; g != nil {
		for _, v := range []float64{g.X, g.Y, g.Width, g.Height} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return errors.New("a region needs finite numbers")
			}
		}
		if g.X < 0 || g.Y < 0 || g.Width <= 0 || g.Height <= 0 {
			return errors.New("a region needs a position in the window and a positive size")
		}
	}
	return nil
}

// UICaptureCommand is a UICaptureRequest on its way to the app.
type UICaptureCommand struct {
	RequestID string `json:"requestId"`
	UICaptureRequest
}

// UICapture is a picture of an app's window.
type UICapture struct {
	App string `json:"app"`
	PID int    `json:"pid"`
	// View is the view the app was asked to show, or "".
	View string `json:"view,omitempty"`
	PNG  []byte `json:"png"`
	// Width and Height are the picture's, in pixels.
	Width  int `json:"width"`
	Height int `json:"height"`
	// Scale is the number of pixels per point: 2 on a Retina display, less when the app made the picture smaller to stay below UICaptureMaxBytes.
	Scale float64 `json:"scale"`
	// Reduced means the picture has fewer pixels than the window.
	Reduced bool `json:"reduced,omitempty"`
	// WindowWidth and WindowHeight are the size of the window in points.
	WindowWidth  float64 `json:"windowWidth"`
	WindowHeight float64 `json:"windowHeight"`
}

// UICaptureResult answers a UICaptureCommand, with Error or Capture.
type UICaptureResult struct {
	RequestID string     `json:"requestId"`
	Error     string     `json:"error,omitempty"`
	Capture   *UICapture `json:"capture,omitempty"`
}
