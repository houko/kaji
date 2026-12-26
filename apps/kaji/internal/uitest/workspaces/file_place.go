//go:build !js

package workspaces

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// FilePlace covers going from one open file to another and back: the first one shows the lines it was left at.
func FilePlace(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:explorer-file-main.go", 5*time.Second)
	var code strings.Builder
	code.WriteString("package main\n")
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&code, "\nfunc step%d() int { return %d }\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(fixture.DemoWorkspaceCwd(t, d), "main.go"), []byte(code.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:code-editor", 5*time.Second)
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
	app.Type("id:editor-find-input", "step90")
	app.WaitFor("id:editor-find-bar >> text:1/1", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:editor-find-bar", 3*time.Second)
	app.WaitFor("id:code-editor >> text:/func step90/", 3*time.Second)

	app.Press("id:explorer-file-go.mod")
	app.WaitFor("id:code-editor >> text:/^module/", 5*time.Second)
	app.Press("id:editor-tab-main.go")
	app.WaitFor("id:code-editor >> text:/func step90/", 5*time.Second)
	app.Settle()
	app.Screenshot("file-place/back-at-its-lines")
}
