//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
)

// TestKajiProjectContentSearch covers search in files: the dialog opens from its shortcut, lists matching lines grouped by file, narrows with the match-case toggle, reports an invalid regular expression it searched as text, and opens the chosen line in the editor.
func TestKajiProjectContentSearch(t *testing.T) {
	// English whatever the build machine's language, as the assertions read the dialog's words.
	app := startShellTestApp(t, state.BootOptions{SkipFirstRun: true}, nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. The shortcut opens the dialog; typing searches every file of the demo checkout.
	app.Key("mod+alt+f")
	app.WaitFor("id:content-search-palette", 3*time.Second)
	app.WaitFor("text:Type to search across the workspace.", 3*time.Second)
	app.Type("id:content-search-input", "greet")
	app.WaitFor("id:content-search-file-main.go", 5*time.Second)
	app.WaitFor("id:content-search-match-main.go-8", 3*time.Second)
	app.WaitFor("id:content-search-match-main.go-20", 3*time.Second)
	app.WaitFor("id:content-search-status >> text:2 results in 1 file", 3*time.Second)
	app.Settle()
	app.Screenshot("content-search/after-results")

	// 2. Case-insensitive search also finds the lowercase module path; Match case drops it.
	app.Clear("id:content-search-input")
	app.Type("id:content-search-input", "Kaji")
	app.WaitFor("id:content-search-match-go.mod-1", 5*time.Second)
	app.WaitFor("id:content-search-match-README.md-1", 3*time.Second)
	app.Press("id:content-search-case")
	app.WaitForGone("id:content-search-match-go.mod-1", 5*time.Second)
	app.WaitFor("id:content-search-match-README.md-1", 3*time.Second)
	app.WaitFor("id:content-search-match-main.go-10", 3*time.Second)
	app.Settle()
	app.Screenshot("content-search/after-match-case")
	app.Press("id:content-search-case")

	// 3. An invalid regular expression is searched as text and says so.
	app.Press("id:content-search-regex")
	app.Clear("id:content-search-input")
	app.Type("id:content-search-input", "greet(")
	app.WaitFor("id:content-search-status >> text:Invalid regular expression, searching as text", 5*time.Second)
	app.WaitFor("id:content-search-match-main.go-20", 3*time.Second)
	app.Settle()
	app.Screenshot("content-search/after-regex-fallback")

	// 4. Down moves to the second match and Return opens the file at that line.
	app.Key("down")
	app.Key("enter")
	app.WaitForGone("id:content-search-palette", 3*time.Second)
	app.WaitFor("id:editor-tab-main.go", 5*time.Second)
	app.WaitFor("id:code-editor", 5*time.Second)
	app.Settle()
	app.Screenshot("content-search/after-open-match")

	// The toggles are remembered: reopening keeps regex on and the last query.
	app.Key("mod+alt+f")
	app.WaitFor("id:content-search-palette", 3*time.Second)
	app.WaitFor("id:content-search-match-main.go-20", 5*time.Second)
}
