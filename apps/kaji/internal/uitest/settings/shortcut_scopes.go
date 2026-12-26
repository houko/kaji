//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// ShortcutScopes: the command center shows the key bound to each action now, a rebind in Settings → Shortcuts shows there at once, the shortcuts list is grouped by where the keys work, a global action refuses a key without a modifier, and an action with no row of its own runs from the palette.
func ShortcutScopes(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	// The platform's key labels and the refusal in English (englishStorage), as this build shows them: ⇧⌘F on Apple platforms, Ctrl+Shift+F elsewhere. Headless runs as macOS, whose views take the keyboard focus the shortcut recorder needs; a target keeps its own OS.
	var search, searchKey, reboundKey, themeKey, refusal string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		searchKey, reboundKey, themeKey = cx.KeyLabel("mod+shift+f"), cx.KeyLabel("mod+alt+j"), cx.KeyLabel("mod+alt+t")
		search = locales.In("en").SearchChatsTitle()
		refusal = locales.In("en").ShellShortcutNeedsModifier(cx.KeyLabel("a"), cx.KeyLabel("mod+a"))
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{OS: core.OSMacOS}), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 5*time.Second)

	// 1. The palette's row shows the current key, labelled for this platform.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", search)
	app.WaitFor("id:command-center-palette >> text:"+searchKey, 3*time.Second)
	// The first Escape clears the query, the second closes the palette.
	app.Key("escape")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 3*time.Second)

	// Settings → Shortcuts lists the actions under where their keys work.
	app.Press("id:nav-settings")
	app.Press("id:settings-nav-shortcuts")
	app.WaitFor("id:settings-shortcuts", 3*time.Second)
	for _, scope := range []string{"global", "not-editing", "list", "slot", "composer", "dispatch", "review", "system"} {
		app.WaitFor("id:shortcut-scope-"+scope, 3*time.Second)
	}
	app.WaitFor("id:shortcut-scope-global >> id:shortcut-key-search.chats", 3*time.Second)
	app.WaitFor("id:shortcut-scope-not-editing >> id:shortcut-key-session.interrupt", 3*time.Second)
	app.WaitFor("id:shortcut-scope-slot >> id:shortcut-key-attention.approve", 3*time.Second)
	app.WaitFor("id:shortcut-scope-composer >> id:shortcut-key-composer.stash", 3*time.Second)
	app.WaitFor("id:shortcut-scope-review >> id:shortcut-key-review.file.next", 3*time.Second)
	app.WaitFor("id:shortcut-scope-list >> id:shortcut-key-list.down", 3*time.Second)
	app.WaitFor("id:shortcut-scope-dispatch >> id:shortcut-key-dispatch.send.stay", 3*time.Second)
	app.Screenshot("shortcuts/after-grouped")

	// 2. Rebinding the action in Settings shows in the palette at once.
	app.Press("id:shortcut-record-search.chats")
	app.Key("mod+alt+j")
	app.WaitFor("id:shortcut-key-search.chats >> text:"+reboundKey, 3*time.Second)
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", search)
	app.WaitFor("id:command-center-palette >> text:"+reboundKey, 3*time.Second)
	if app.Exists("id:command-center-palette >> text:" + searchKey) {
		t.Fatal("the palette still shows the old key after a rebind")
	}
	app.Screenshot("palette/after-live-keys")
	// The first Escape clears the query, the second closes the palette.
	app.Key("escape")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	app.Key("mod+alt+j")
	app.WaitFor("id:chat-search-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:chat-search-dialog", 3*time.Second)

	// 3. A global action refuses a key without a modifier, and keeps its own.
	app.Press("id:shortcut-record-theme.cycle")
	app.Key("a")
	app.WaitFor("text:"+refusal, 3*time.Second)
	app.Key("escape")
	fixture.ExpireToasts(app)
	app.WaitFor("id:shortcut-key-theme.cycle >> text:"+themeKey, 3*time.Second)

	// An action with no row of its own runs from its generic row.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "Home")
	app.Key("enter")
	app.WaitFor("id:home-surface", 3*time.Second)
}
