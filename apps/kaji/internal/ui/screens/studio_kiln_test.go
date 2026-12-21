//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	studioassets "github.com/yldm-ai/kaji-assets/runtime/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

func TestGLBPanel(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetSubtreeAppearance(core.AppearanceDark)
		cx.SetTheme(theme.CampusTheme(""))
		panel := studioKiln(cx, func() {}, func() bool { return false }, func() string { return "" }, func(string) {})
		return core.View{Style: core.Style{FlexGrow: 1, Padding: core.All(18), Background: core.RGB(0x13263d)}, Children: []core.Node{panel()}}
	}, nsgotest.Size(540, 460), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitFor("id:kiln-open-glb", 4*time.Second)
	model, err := studioassets.Files.ReadFile("models/mira.glb")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mira.glb")
	if err := os.WriteFile(path, model, 0644); err != nil {
		t.Fatal(err)
	}
	app.PickFiles = func(nsgotest.FilePick) []core.File { return []core.File{{Path: path}} }
	app.Press("id:kiln-open-glb")
	app.WaitFor("id:model-orbit", 10*time.Second)
	app.Press("id:kiln-close-glb")
	app.WaitFor("id:kiln-brief", 3*time.Second)

	path = filepath.Join(t.TempDir(), "Large.glb")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, (128<<20)+1); err != nil {
		t.Fatal(err)
	}
	app.Press("id:kiln-open-glb")
	app.WaitFor("text:GLB files must be 128 MiB or smaller", 5*time.Second)
}
