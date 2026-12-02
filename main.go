package main

import (
	"os"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/shell"
	_ "github.com/yldm/kaji/locales"
)

func Root(cx *core.Scope) core.Node {
	return RootWithOptions(cx, state.BootOptions{
		DaemonURL:      os.Getenv("KAJI_DAEMON_URL"),
		AutoStartLocal: true,
	})
}

func RootWithOptions(cx *core.Scope, opts state.BootOptions) core.Node {
	app := state.NewAppState(cx, opts)
	return shell.Root{App: app}
}

func main() {
	nsgo.Run(Root, nsgo.WindowSize(1280, 820), nsgo.WindowMaximized())
}
