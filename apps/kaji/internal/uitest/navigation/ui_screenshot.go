//go:build !js

package navigation

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shownView names the view the window shows, by something only that view has.
func shownView(app *nsgotest.App) string {
	for view, selector := range map[string]string{
		protocol.UIViewHome: "id:home-dispatch-input", protocol.UIViewSwarm: "id:fleet-open-cleanup",
		protocol.UIViewAutomations: "id:automations-tab-schedules", protocol.UIViewStatus: "id:settings-nav-shortcuts",
	} {
		if app.Exists(selector) {
			return view
		}
	}
	return ""
}

// captureUI asks the app through its daemon, as `kaji ui screenshot` does, while the app goes on.
func captureUI(t *testing.T, app *nsgotest.App, cl *client.Client, req protocol.UICaptureRequest) (protocol.UICapture, error) {
	t.Helper()
	type answer struct {
		shot protocol.UICapture
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		shot, err := cl.CaptureUI(ctx, req)
		done <- answer{shot, err}
	}()
	var got answer
	app.WaitUntil(45*time.Second, func() bool {
		select {
		case got = <-done:
			return true
		default:
			return false
		}
	})
	return got.shot, got.err
}

// UIScreenshot covers `kaji ui screenshot` from the daemon to the app's window: the app registers by itself, takes the picture in the view asked for, goes back to where the user was without a trace in Back, cuts a region at full resolution, tells the user of the picture but keeps that notice out of the next one, and passes on why it cannot take one. On a target the pictures are of the real window; headless, the test draws them.
func UIScreenshot(t *testing.T) {
	const width, height = 1280, 820
	view, opts, cl, _ := homeTestApp(t, width, height, nil)
	app := nsgotest.StartApp(t, func(root *core.Scope) { root.SetMainView(view) }, opts...)
	var views []string
	var noticed bool
	if fixture.Headless() {
		var window bytes.Buffer
		if err := png.Encode(&window, image.NewNRGBA(image.Rect(0, 0, width*2, height*2))); err != nil {
			t.Fatal(err)
		}
		app.CaptureSurface = func(target *nsgotest.View) ([]byte, error) {
			if target != nil {
				t.Error("the picture is of one view and not of the window")
			}
			views = append(views, shownView(app))
			noticed = noticed || app.Exists("id:cli-activity-done")
			return window.Bytes(), nil
		}
	}
	app.WaitFor("id:home-dispatch-input", 5*time.Second)
	// The app registers on its own goroutine once it is connected.
	deadline := time.Now().Add(10 * time.Second)
	shot, err := captureUI(t, app, cl, protocol.UICaptureRequest{})
	for err != nil && strings.Contains(err.Error(), "is connected") && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		shot, err = captureUI(t, app, cl, protocol.UICaptureRequest{})
	}
	check := func(shot protocol.UICapture, wantWidth, wantHeight float64) {
		t.Helper()
		cfg, err := png.DecodeConfig(bytes.NewReader(shot.PNG))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Width != shot.Width || cfg.Height != shot.Height || shot.Reduced || shot.PID == 0 || shot.App == "" {
			t.Errorf("a %dx%d picture is described as %dx%d, reduced %v, app %q, PID %d", cfg.Width, cfg.Height, shot.Width, shot.Height, shot.Reduced, shot.App, shot.PID)
		}
		// A display may place the window between pixels.
		if dw, dh := float64(shot.Width)-wantWidth*shot.Scale, float64(shot.Height)-wantHeight*shot.Scale; shot.Scale < 1 || dw < -2 || dw > 2 || dh < -2 || dh > 2 {
			t.Errorf("%dx%d pixels at %g per point, want %gx%g points", shot.Width, shot.Height, shot.Scale, wantWidth, wantHeight)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	check(shot, shot.WindowWidth, shot.WindowHeight)
	if fixture.Headless() && (shot.WindowWidth != width || shot.WindowHeight != height || shot.Scale != 2) {
		t.Errorf("window %gx%g at %g", shot.WindowWidth, shot.WindowHeight, shot.Scale)
	}

	for _, view := range []string{protocol.UIViewSwarm, protocol.UIViewStatus, protocol.UIViewAutomations} {
		shot, err := captureUI(t, app, cl, protocol.UICaptureRequest{View: view, Region: &protocol.UIRegion{X: 100, Y: 50, Width: 300, Height: 200}})
		if err != nil {
			t.Fatalf("%s: %v", view, err)
		}
		check(shot, 300, 200)
		if shot.View != view {
			t.Errorf("a picture of %q is described as one of %q", view, shot.View)
		}
		app.WaitFor("id:home-dispatch-input", 5*time.Second)
	}
	if _, err := captureUI(t, app, cl, protocol.UICaptureRequest{View: protocol.UIViewSessions}); err == nil || !strings.Contains(err.Error(), "no session is open") {
		t.Errorf("sessions without an open one: %v", err)
	}
	if fixture.Headless() {
		if got, want := strings.Join(views, " "), "home swarm status automations"; got != want {
			t.Errorf("the pictures show %q, want %q", got, want)
		}
		if noticed {
			t.Error("a picture shows the notice of the one before it")
		}
	}
	if app.Exists("id:nav-back") {
		t.Error("Back leads to a view the user did not open")
	}

	if _, err := captureUI(t, app, cl, protocol.UICaptureRequest{Region: &protocol.UIRegion{X: 5000, Width: 10, Height: 10}}); err == nil || !strings.Contains(err.Error(), "outside the window") {
		t.Errorf("a region outside the window: %v", err)
	}
	if fixture.Headless() {
		app.CaptureSurface = func(*nsgotest.View) ([]byte, error) { return nil, errors.New("the display is asleep") }
		if _, err := captureUI(t, app, cl, protocol.UICaptureRequest{View: protocol.UIViewSwarm}); err == nil || !strings.Contains(err.Error(), "the display is asleep") {
			t.Errorf("a window that cannot be drawn: %v", err)
		}
		app.WaitFor("id:home-dispatch-input", 5*time.Second)
	}
}
