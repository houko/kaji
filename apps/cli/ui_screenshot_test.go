//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIScreenshotAsksTheDesktopApp(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	dir := t.TempDir()
	shoot := func(file string, args ...string) (string, error) {
		return runCLI(t, append([]string{"--host", d.WSURL(), "ui", "screenshot", file}, args...)...)
	}
	missing := filepath.Join(dir, "missing.png")
	if _, err := shoot(missing); err == nil || !strings.Contains(err.Error(), "no Kaji desktop app on this computer is connected") {
		t.Fatalf("without an app: %v", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("a failed screenshot left a file: %v", err)
	}

	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewNRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	asked := make(chan protocol.UICaptureRequest, 4)
	var app *client.Client
	app = client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{OnUICapture: func(cmd protocol.UICaptureCommand) {
		asked <- cmd.UICaptureRequest
		go func() {
			_ = app.SendUICaptureResult(context.Background(), protocol.UICaptureResult{RequestID: cmd.RequestID, Capture: &protocol.UICapture{
				View: cmd.View, PNG: picture.Bytes(), Width: 80, Height: 40, Scale: 2, WindowWidth: 1280, WindowHeight: 820,
			}})
		}()
	}})
	if err := app.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.RegisterUIHost(t.Context(), protocol.UIHostRegistration{PID: 4711, Name: "Kaji"}); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "swarm.png")
	out, err := shoot(file, "--view", "swarm", "--region", "10,20,40,20", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var printed struct {
		File, View    string
		Width, Height int
		Scale         float64
		PID           int
	}
	if err := json.Unmarshal([]byte(out), &printed); err != nil || printed.File != file || printed.View != "swarm" || printed.Width != 80 || printed.Height != 40 || printed.Scale != 2 || printed.PID != 4711 {
		t.Fatalf("printed %s (%v)", out, err)
	}
	if got := <-asked; got.View != "swarm" || got.Region == nil || *got.Region != (protocol.UIRegion{X: 10, Y: 20, Width: 40, Height: 20}) {
		t.Fatalf("the app was asked for %+v", got)
	}
	saved, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(saved, picture.Bytes()) {
		t.Fatalf("the file differs from the app's picture: %v", err)
	}
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("file mode %v, %v", info.Mode(), err)
	}

	for name, c := range map[string]struct {
		file string
		args []string
		want string
	}{
		"an existing file":        {file, nil, "exists already"},
		"no PNG":                  {filepath.Join(dir, "a.jpg"), nil, ".png"},
		"a missing folder":        {filepath.Join(dir, "no", "a.png"), nil, "no such file"},
		"an unknown view":         {missing, []string{"--view", "nowhere"}, "choose one of home, sessions, swarm, status"},
		"half a region":           {missing, []string{"--region", "1,2"}, "X,Y,WIDTH,HEIGHT"},
		"a long wait":             {missing, []string{"--wait", "1m"}, "between 0 and 10 seconds"},
		"an empty region":         {missing, []string{"--region", "1,2,0,4"}, "positive size"},
		"a view of a named panel": {missing, []string{"--window", "3", "--view", "swarm"}, "remove --window"},
		"another app":             {missing, []string{"--pid", "12"}, "no Kaji app with process ID 12"},
	} {
		if name == "a missing folder" && runtime.GOOS == "windows" {
			continue
		}
		if _, err := shoot(c.file, c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if len(asked) != 0 {
		t.Error("the app was asked for a picture the command refuses")
	}
}
