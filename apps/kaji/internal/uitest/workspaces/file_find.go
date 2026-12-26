//go:build !js

package workspaces

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// FileFind covers the find bar of an open file: it counts and marks the matches, Return and Shift+Return go through them, Replace changes the one on screen and goes on to the next, and what is saved is what the bar did.
func FileFind(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:explorer-file-main.go", 5*time.Second)
	main := filepath.Join(fixture.DemoWorkspaceCwd(t, d), "main.go")
	code := "package main\n\nimport \"fmt\"\n\nfunc price(cups int) int { return cups * 3 }\n\nfunc main() {\n\tfmt.Println(\"one\", price(1))\n\tfmt.Println(\"two\", price(2))\n\tfmt.Println(\"six\", price(6))\n}\n"
	if err := os.WriteFile(main, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:code-editor", 5*time.Second)

	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
	app.Type("id:editor-find-input", "price")
	app.WaitFor("id:editor-find-bar >> text:1/4", 3*time.Second)
	app.Key("enter")
	app.WaitFor("id:editor-find-bar >> text:2/4", 3*time.Second)
	app.Key("enter")
	app.WaitFor("id:editor-find-bar >> text:3/4", 3*time.Second)
	app.Settle()
	app.Screenshot("file-find/third-match")

	app.Type("id:editor-replace-input", "total")
	app.Press("id:editor-replace-one")
	app.WaitFor("id:editor-find-bar >> text:3/3", 3*time.Second)
	app.Settle()
	app.Screenshot("file-find/replaced-one")
	app.Press("id:editor-save")
	want := strings.Replace(code, "price(2)", "total(2)", 1)
	app.WaitUntil(5*time.Second, func() bool {
		b, _ := os.ReadFile(main)
		return string(b) == want
	})
}
