package main

import (
	"os"
	"path/filepath"
	"strings"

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
	nsgo.Run(Root, nsgo.WindowSize(1280, 820), nsgo.WindowMaximized(), nsgo.LaunchFiles(launchProjectPaths))
}

// launchProjectPaths picks the folders a Windows or Linux launch asks to open, as Paseo's open-project routing does: existing paths given positionally, or the one after --open-project. They arrive at desktop.OnOpenFiles, also when a second launch hands them to the running app.
func launchProjectPaths(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--open-project" && i+1 < len(args) {
			i++
			arg = args[i]
		} else if strings.HasPrefix(arg, "-") {
			continue
		}
		abs, err := filepath.Abs(arg)
		if err != nil {
			continue
		}
		if _, err := os.Stat(abs); err == nil {
			out = append(out, abs)
		}
	}
	return out
}
