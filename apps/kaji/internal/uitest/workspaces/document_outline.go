//go:build !js

package workspaces

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// outlinedPlan is a document long enough to be read by its sections, with a link to one.
func outlinedPlan() string {
	var b strings.Builder
	b.WriteString("# Release plan\n\nStart with [the rollout](#rollout).\n\n")
	for _, s := range []string{"## Goals", "## Preparation", "### Test devices", "### Translations", "## Rollout", "## After the release"} {
		b.WriteString(s + "\n\n")
		n := 12
		if s == "## After the release" {
			n = 1
		}
		for range n {
			b.WriteString("Every step here has an owner and a day, and the next one waits until it is done and written down.\n\n")
		}
	}
	return b.String()
}

// headingAtTop waits until the heading text starts at the top of the document.
func headingAtTop(app *nsgotest.App, text string) {
	app.WaitUntil(3*time.Second, func() bool {
		y := app.Find("id:editor-markdown-text >> text:"+text).WindowFrame().Origin.Y - app.Find("id:editor-markdown-preview").WindowFrame().Origin.Y
		return y > -2 && y < 2
	})
}

// DocumentOutline reads a long Markdown file by its outline and by a link to one of its headings.
func DocumentOutline(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1440, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:explorer-file-README.md", 5*time.Second)
	if err := os.WriteFile(filepath.Join(fixture.DemoWorkspaceCwd(t, d), "README.md"), []byte(outlinedPlan()), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:editor-outline >> text:After the release", 10*time.Second)
	app.Press("id:editor-outline-preparation")
	headingAtTop(app, "Preparation")
	if !app.Find("id:editor-outline-preparation").Props.Selected {
		t.Error("the section opened is not marked")
	}
	app.Settle()
	app.Screenshot("document-outline/beside")
	// The last section cannot reach the top, and is still the one marked.
	app.Press("id:editor-outline-after-the-release")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:editor-outline-after-the-release").Props.Selected })
	// Reading on marks the section that comes to the top.
	app.Scroll("id:editor-markdown-preview", -100000)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:editor-outline-release-plan").Props.Selected })
	app.Press("id:editor-markdown-text >> text:the rollout")
	headingAtTop(app, "Rollout")

	app.Press("id:editor-outline-toggle")
	app.WaitForGone("id:editor-outline", 3*time.Second)
	app.Press("id:editor-outline-toggle")
	app.WaitFor("id:editor-outline", 3*time.Second)
	app.Press("id:editor-view-source")
	app.WaitForGone("id:editor-outline", 3*time.Second)
	app.WaitForGone("id:editor-outline-toggle", 3*time.Second)
}

// DocumentOutlinePhone opens a section from the file's menu on a phone.
func DocumentOutlinePhone(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	writeTreeFile(t, ws.Workspace.Cwd, "plan.md", outlinedPlan())
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-entry-plan.md", 8*time.Second)
	app.Press("id:explorer-entry-plan.md")
	app.WaitFor("id:editor-markdown-text", 10*time.Second)
	app.Press("id:editor-more")
	app.WaitFor("id:editor-outline", 3*time.Second)
	app.Press("id:editor-outline")
	app.WaitFor("id:editor-outline-sheet >> id:editor-outline-translations", 3*time.Second)
	app.Settle()
	app.Screenshot("document-outline/phone")
	app.Press("id:editor-outline-translations")
	app.WaitForGone("id:editor-outline-sheet", 3*time.Second)
	headingAtTop(app, "Translations")
}
