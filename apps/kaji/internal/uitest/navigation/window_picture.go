//go:build !js

package navigation

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/internal/windowshot"
)

// browserWindow draws a window with a page in it.
func browserWindow(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 640, 420))
	fill := func(r image.Rectangle, c color.RGBA) { draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src) }
	fill(img.Bounds(), color.RGBA{255, 255, 255, 255})
	fill(image.Rect(0, 0, 640, 44), color.RGBA{228, 230, 235, 255})
	for i, c := range []color.RGBA{{255, 95, 87, 255}, {254, 188, 46, 255}, {40, 200, 64, 255}} {
		fill(image.Rect(16+i*20, 16, 28+i*20, 28), c)
	}
	fill(image.Rect(40, 76, 300, 100), color.RGBA{40, 48, 66, 255})
	for y := 130; y < 380; y += 40 {
		fill(image.Rect(40, y, 600, y+22), color.RGBA{238, 241, 246, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// WindowPicture covers the system-wide key that puts a picture of the window in front into the message: it has no key until the user records one, asks for the permission only when it is pressed, says how to give a refused one, and leaves the picture in the composer without sending it. Taking the picture itself is the system's; the test answers in its place.
func WindowPicture(t *testing.T) {
	if !windowshot.Supported {
		t.Skip("taking a picture of another app's window is on macOS only")
	}
	take := state.TakeWindowPicture
	taken := make(chan int, 4)
	picture := browserWindow(t)
	state.TakeWindowPicture = func(_ context.Context, front int) (windowshot.Picture, error) {
		taken <- front
		return windowshot.Picture{App: "Safari", PNG: picture}, nil
	}
	t.Cleanup(func() { state.TakeWindowPicture = take })

	view, opts, cl, _ := homeTestApp(t, 1280, 820, nil)
	app := nsgotest.StartApp(t, func(root *core.Scope) { root.SetMainView(view) }, opts...)
	app.PermissionAnswers[core.PermissionScreenRecording] = core.PermissionDenied
	app.WaitFor("id:home-dispatch-input", 5*time.Second)
	press := func() {
		t.Helper()
		if fixture.Headless() {
			app.HotKey("mod+alt+shift+p")
			return
		}
		// Only the operating system presses such a key on a target; the command palette runs the same action.
		app.Key("mod+k")
		app.WaitFor("id:command-center-palette", 3*time.Second)
		app.Type("id:command-center-palette >> role:textbox", "front window")
		app.Press("id:command-center-palette >> role:option >> text:Attach a picture of the front window")
	}

	app.Press("id:nav-settings")
	app.Press("id:settings-nav-shortcuts")
	app.WaitFor("id:shortcut-scope-system >> id:shortcut-key-composer.window-picture", 3*time.Second)
	app.Press("id:shortcut-record-composer.window-picture")
	app.Key("mod+alt+shift+p")
	app.WaitForGone("id:shortcut-key-composer.window-picture >> text:Press keys…", 3*time.Second)
	app.ScrollIntoView("id:shortcut-key-composer.window-picture")
	app.Settle()
	app.Screenshot("window-picture/settings")
	if got := app.Permissions[core.PermissionScreenRecording]; got != core.PermissionNotAsked {
		t.Fatalf("recording a key asked for the permission: %v", got)
	}
	app.Press("id:nav-home")
	app.WaitFor("id:home-dispatch-input", 3*time.Second)

	press()
	app.WaitFor("text:/^Kaji may not see the windows of other apps yet/", 5*time.Second)
	app.Settle()
	app.Screenshot("window-picture/refused")
	if len(taken) != 0 {
		t.Fatal("a picture was taken without the permission")
	}
	if fixture.Headless() {
		app.Press("role:alert >> role:button >> text:Allow")
		if app.Guide != core.PermissionScreenRecording {
			t.Fatalf("Allow guides to %q", app.Guide)
		}
	}
	app.GrantPermission(core.PermissionScreenRecording)
	fixture.ExpireToasts(app)

	press()
	app.WaitFor("text:/^Safari .*png$/", 10*time.Second)
	app.WaitFor("id:home-dispatch-input", 3*time.Second)
	app.Settle()
	app.Screenshot("window-picture/composer")
	if len(taken) != 1 {
		t.Fatalf("%d pictures were taken, want one", len(taken))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if started, err := cl.ListWorkspaces(ctx, false); err != nil || len(started) != 0 {
		t.Fatalf("the picture was sent: %+v, %v", started, err)
	}
}
