//go:build !js

package workspaces

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// WrapLines covers the one switch that wraps long lines in the file editor and the diffs: it keeps the lines in view and what can be undone, and the diffs follow it.
func WrapLines(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:explorer-file-main.go", 5*time.Second)
	var code strings.Builder
	code.WriteString("package main\n")
	for i := 1; i <= 90; i++ {
		fmt.Fprintf(&code, "\n// step%d %sends%d\n", i, strings.Repeat("moves the boat along the quay ", 14), i)
	}
	if err := os.WriteFile(filepath.Join(fixture.DemoWorkspaceCwd(t, d), "main.go"), []byte(code.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:code-editor", 5*time.Second)
	app.Settle()
	// The row at the cursor holds the whole line until lines wrap.
	const whole = "id:code-editor >> text:/step1 .*ends1$/"
	app.WaitFor(whole, 3*time.Second)
	app.Type("id:code-editor", "tide")
	app.WaitFor("id:editor-tab-main.go >> text:/•/", 3*time.Second)
	app.Settle()
	app.Screenshot("wrap-lines/editor-scrolls")
	app.Press("id:editor-wrap-lines")
	app.WaitForGone(whole, 3*time.Second)
	app.WaitFor("id:code-editor >> text:/ends1$/", 3*time.Second)
	app.Settle()
	app.Screenshot("wrap-lines/editor-wraps")

	// What was typed before the switch can still be undone.
	app.Focus("id:code-editor")
	app.Key("mod+z")
	app.WaitForGone("id:editor-tab-main.go >> text:/•/", 3*time.Second)

	// The diff follows the same switch and has one of its own.
	app.Press("id:station-diff")
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer", 8*time.Second)
	app.Settle()
	app.Screenshot("wrap-lines/diff-wraps")
	height := func() core.Points { return app.Query("id:diff-file-main.go >> id:diff-viewer")[0].Bounds().Size.Height }
	wrapped := height()
	app.Press("id:diff-wrap-lines")
	app.WaitUntil(3*time.Second, func() bool { return height() < wrapped })
	app.Settle()
	app.Screenshot("wrap-lines/diff-scrolls")
	app.Press("id:diff-wrap-lines")
	app.WaitUntil(3*time.Second, func() bool { return height() == wrapped })
}
