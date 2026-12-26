package main

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/kaji/internal/errtrack"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localbuild"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uiserver"
	_ "github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

//go:embed nsgo.yaml
var projectConfig []byte

func Root(cx *core.Scope) core.Node {
	opts := state.BootOptions{LaunchStudio: os.Getenv("KAJI_LAUNCH_STUDIO") == "1", DaemonURL: os.Getenv("KAJI_DAEMON_URL"), AutoStartLocal: true, LocalRevision: developmentRevision}
	if !core.App().Development && developmentRevision == "" {
		opts.BackendKey, _ = backendrelease.Key(projectConfig)
	}
	if opts.DaemonURL == "" {
		server, session := os.Getenv("KAJI_RESTART_SERVER"), os.Getenv("KAJI_RESTART_SESSION")
		_ = os.Unsetenv("KAJI_RESTART_SERVER")
		_ = os.Unsetenv("KAJI_RESTART_SESSION")
		if server != "" && session != "" {
			opts.LaunchSession = &state.SessionDeepLink{ServerID: server, SessionID: session}
			opts.SkipFirstRun = true
		}
	}
	if developmentRevision != "" && opts.DaemonURL != "" {
		server, session := os.Getenv("KAJI_LAB_SERVER"), os.Getenv("KAJI_LAB_SESSION")
		if server != "" && session != "" {
			opts.LaunchSession = &state.SessionDeepLink{ServerID: server, SessionID: session}
			opts.SkipFirstRun = true
		}
	}
	return shell.RootWithOptions(cx, opts)
}

var developmentRevision string

func main() {
	if developmentRevision != "" && len(os.Args) == 2 && os.Args[1] == "--kaji-development-probe" {
		if os.Getenv("KAJI_DESKTOP_PROBE") == "1" && (core.App().ID != "dev.yldm.kaji" || core.App().Name != "Kaji") {
			fmt.Fprint(os.Stderr, "unexpected desktop application identity")
			return
		}
		fmt.Printf("%s %d", developmentRevision, protocol.ProtocolVersion)
		return
	}
	if localbuild.Forward() {
		return
	}
	// A press can start the app without its window, so this is set before Run.
	widget.OnAction(state.HandleLivePress)
	nsgo.Run(appMain(Root), nsgo.WindowSize(1280, 820), nsgo.WindowMaximized(), nsgo.WindowTitleBar(core.TitleBarHidden, 0), nsgo.LaunchFiles(launchProjectPaths))
}

// The saved regular frame is the restore target of the maximized main window.
func appMain(view func(cx *core.Scope) core.Node) func(app *core.Scope) {
	return func(app *core.Scope) {
		errtrack.Start(app)
		uiserver.Start(app)
		desktop.SetMainWindowFrame(app, state.SavedWindowFrame(app))
		nsgo.SetMainView(app, view)
	}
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
