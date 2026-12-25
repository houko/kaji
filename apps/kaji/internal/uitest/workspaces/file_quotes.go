//go:build !js

package workspaces

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// FileQuotes covers quoting a part of an open file to the session: from the rendered document and from its source, each with its lines, into the composer behind the file.
func FileQuotes(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:explorer-file-README.md", 5*time.Second)
	plan := "# Sign-in plan\n\nThe token is read once when the app starts.\n\n- Refresh the token before it runs out\n- Sign out when the refresh fails\n"
	if err := os.WriteFile(filepath.Join(fixture.DemoWorkspaceCwd(t, d), "README.md"), []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:editor-markdown-preview >> text:/The token is read once/", 10*time.Second)

	// A target reports real selections only, so the rendered document is quoted headless.
	if fixture.Headless() {
		line := "text:/The token is read once/"
		app.SelectTextRange("id:editor-markdown-text", line, 4, line, 22)
		app.WaitFor("id:quote-selection", 3*time.Second)
		app.Press("id:quote-selection")
		app.WaitForGone("id:quote-selection", 3*time.Second)
		app.WaitFor("text:README.md:3 added to your message", 3*time.Second)
	}

	app.Press("id:editor-view-source")
	app.WaitFor("id:code-editor", 5*time.Second)
	app.Focus("id:code-editor")
	for range 4 {
		app.Key("down")
	}
	if app.Exists("id:quote-selection") {
		t.Fatal("a quote is offered while nothing is selected")
	}
	app.Key("shift+down")
	app.Key("shift+down")
	app.WaitFor("id:quote-selection", 3*time.Second)
	app.Settle()
	app.Screenshot("file-quotes/selection")
	app.Press("id:quote-selection")
	app.WaitForGone("id:quote-selection", 3*time.Second)

	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:composer-context-attachment-file_quote", 5*time.Second)
	app.WaitFor("id:composer-context-attachment-file_quote >> text:README.md:5-6", 3*time.Second)
	app.Settle()
	app.Screenshot("file-quotes/composer")
}
