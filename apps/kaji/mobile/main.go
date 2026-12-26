// Command mobile is Kaji for iPhone, iPad and Android: a shell of its own over the core that the desktop app in the parent directory uses too.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile"
	_ "github.com/yldm-ai/kaji/apps/kaji/locales"
)

func main() {
	// A press on the widget or the Live Activity can start the app without its window, so this is set before Run.
	widget.OnAction(state.HandleLivePress)
	nsgo.Run(func(cx *core.Scope) core.Node { return mobile.RootWithOptions(cx, state.BootOptions{}) })
}
