//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

// NoForwardEnv makes a kaji command run in the very binary that was called. SSH host setup sets it by this name on hosts whose CLI may have any version.
const NoForwardEnv = "KAJI_NO_FORWARD"

// ForwardToDaemonBuild runs the command line in the build that the daemon of its home updated itself to, when that is newer than this binary. An update replaces the daemon but not the file on PATH, which may belong to root, a package or an app bundle. It returns when this binary is the one to go on.
//
// Note: why the file is not replaced: see .agents/notes/implemented/bug-fix/2026-12-26-the-cli-runs-as-the-daemons-build.md.
func ForwardToDaemonBuild(root *cobra.Command, args []string) {
	off := os.Getenv(NoForwardEnv) != ""
	// Daemons and sessions started from here must not inherit it.
	_ = os.Unsetenv(NoForwardEnv)
	if off || !forwards(root, args) {
		return
	}
	home, err := config.ResolveHomeDir(homeFlag(args))
	if err != nil {
		return
	}
	binary := daemonBuildBinary(home)
	if binary == "" {
		return
	}
	if err := forwardTo(binary, append(os.Environ(), NoForwardEnv+"=1")); err != nil {
		slog.Warn("run the command in the daemon's build", "binary", binary, "err", err)
	}
}

// bare reports whether the command line names no command, so that kaji shows its welcome. That must come at once from the binary that was called, whatever state the daemon and its builds are in.
func bare(args []string) bool {
	fs := pflag.NewFlagSet("", pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolP("help", "h", false, "")
	fs.String("home", "", "")
	return fs.Parse(args) == nil && fs.NArg() == 0 && !fs.Changed("help")
}

// forwards reports whether another build may run the command line. Bare kaji does not need one. A daemon, its workers and what a rollout offers are the binary they were started as, and a service must not name a build that is cleaned up later.
func forwards(root *cobra.Command, args []string) bool {
	// An unknown command is found as root: a newer build may know it.
	cmd, _, _ := root.Find(args)
	if bare(args) {
		return false
	}
	for c := cmd; c != nil && c.HasParent(); c = c.Parent() {
		if strings.HasPrefix(c.Name(), "_") {
			return false
		}
		switch strings.TrimPrefix(c.CommandPath(), root.Name()+" ") {
		case "daemon run", "daemon service", "rollout apply":
			return false
		}
	}
	return true
}

// homeFlag reads --home from a command line that may have flags this build does not know.
func homeFlag(args []string) string {
	fs := pflag.NewFlagSet("", pflag.ContinueOnError)
	fs.ParseErrorsAllowlist.UnknownFlags = true
	fs.SetOutput(io.Discard)
	fs.BoolP("help", "h", false, "")
	home := fs.String("home", "", "")
	_ = fs.Parse(args)
	return *home
}

// startTimeout is how long a build may take to print its version. The system can check a new program for a few seconds when it runs for the first time.
var startTimeout = 5 * time.Second

// starts reports whether binary runs and ends in time.
func starts(binary string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "version")
	cmd.Env = append(os.Environ(), NoForwardEnv+"=1")
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	return ctx.Err() == nil && (err == nil || errors.As(err, &exit))
}

// daemonBuildBinary returns the binary of the newer build that the daemon of home runs, or would run when it starts, and "" when this binary is to be used.
func daemonBuildBinary(home string) string {
	next, ok := newerSelection(home)
	if !ok {
		return ""
	}
	selection, err := devrelease.DaemonSelectionPath(home)
	if err != nil || !trustedOwner(selection) {
		return ""
	}
	binary := next.Binary
	if rec, running := config.RunningDaemon(home); running {
		// The daemon runs this file, so it needs no check, which would read all of it for every command. A daemon of any other build has not switched yet, or was put back.
		if next.SHA256 == "" || rec.BuildSHA256 != next.SHA256 {
			return ""
		}
	} else {
		binary = devrelease.ActiveDaemonBinary(home)
		// No daemon shows that this build runs here, and once it replaced this process nothing could end the wait for it.
		if binary != "" && !starts(binary) {
			slog.Warn("the installed update does not start, so this command runs in the older version", "binary", binary)
			return ""
		}
	}
	if binary == "" || !trustedOwner(binary) {
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	self, errSelf := os.Stat(exe)
	target, errTarget := os.Stat(binary)
	if errSelf != nil || errTarget != nil || os.SameFile(self, target) {
		return ""
	}
	return binary
}
