//go:build (darwin && !ios) || windows || (linux && !android)

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	studioassets "github.com/yldm-ai/kaji-assets/runtime/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestKajiGLBViewer(t *testing.T) {
	viewerModel, err := studioassets.Files.ReadFile("models/mira.glb")
	if err != nil {
		t.Fatal(err)
	}
	app, daemon := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	app.WaitFor("id:explorer-file-README.md", 5*time.Second)
	dir := fixture.DemoWorkspaceCwd(t, daemon)
	if err := os.WriteFile(filepath.Join(dir, "Mira.glb"), viewerModel, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Broken.GLB"), []byte("glTF\x00"), 0644); err != nil {
		t.Fatal(err)
	}
	large := filepath.Join(dir, "Large.glb")
	if err := os.WriteFile(large, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(large, protocol.MaxFileDownloadBytes+1); err != nil {
		t.Fatal(err)
	}
	app.Press("label:Refresh")
	app.WaitFor("id:explorer-file-Mira.glb", 5*time.Second)
	app.Press("id:explorer-file-Mira.glb")
	app.WaitFor("id:model-orbit", 10*time.Second)
	app.Advance(600 * time.Millisecond)
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("glb/editor")
		app.Drag("id:model-orbit", core.Point{X: 80, Y: 120}, core.Point{X: 220, Y: 90})
		app.Pinch("id:model-orbit", 1, 1.2, 1.5)
		app.WaitFor("id:model-zoom >> text:150%", 3*time.Second)
		app.Advance(300 * time.Millisecond)
		app.Screenshot("glb/rotated")
		app.Press("id:model-reset")
		app.WaitFor("id:model-zoom >> text:100%", 3*time.Second)
	} else {
		app.Wheel("id:model-orbit", core.Point{Y: -40}, core.Modifiers{})
		app.WaitFor("id:model-zoom >> text:113%", 3*time.Second)
	}
	app.Press("id:model-plus")
	app.Press("id:model-reset")
	app.WaitFor("id:model-zoom >> text:100%", 3*time.Second)
	app.Press("id:explorer-file-Broken.GLB")
	app.WaitFor("text:Can’t display this GLB", 5*time.Second)
	app.Press("id:explorer-file-Large.glb")
	app.WaitFor("text:Workspace previews are limited", 5*time.Second)
	app.Press("id:explorer-file-Mira.glb")
	app.WaitFor("id:model-orbit", 10*time.Second)
	if err := os.WriteFile(filepath.Join(dir, "Mira.glb"), []byte("glTF\x00"), 0644); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:Can’t display this GLB", 10*time.Second)
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:editor-markdown-preview", 5*time.Second)
}
