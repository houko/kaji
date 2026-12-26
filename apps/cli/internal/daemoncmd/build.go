//go:build !js

package daemoncmd

import (
	"context"
	"fmt"
	"os"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Build identifies the build of a kaji binary. Channel is empty for a daemon that predates it.
type Build struct {
	Version string `json:"version"`
	Channel string `json:"channel,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

func cliBuild() Build {
	return Build{server.Version, server.BuildChannel(), server.BuildCommit()}
}

// DaemonBuild reads the build from a daemon status reply.
func DaemonBuild(status map[string]any) Build {
	text := func(key string) string { s, _ := status[key].(string); return s }
	return Build{text("version"), text("channel"), text("commit")}
}

func (b Build) String() string {
	channel := b.Channel
	if channel == "" {
		channel = "unknown build"
	}
	if b.Commit != "" {
		channel += ", " + b.Commit
	}
	return fmt.Sprintf("%s (%s)", b.Version, channel)
}

// Differs reports whether two builds are known to differ. What an older daemon does not report is not a difference.
func (b Build) Differs(other Build) bool {
	known := func(a, b string) bool { return a != "" && b != "" && a != b }
	return known(b.Version, other.Version) || known(b.Channel, other.Channel) || known(b.Commit, other.Commit)
}

// buildLines is the part of `kaji daemon status` that names the builds: one version when the CLI and the daemon agree, and otherwise one line with both and fix, which says how to make them one.
func buildLines(cli, daemon Build, online bool, fix string) string {
	if !online {
		return fmt.Sprintf("CLI:      %s\n", cli)
	}
	if !cli.Differs(daemon) {
		return fmt.Sprintf("Version:  %s\n", cli)
	}
	return fmt.Sprintf("Version:  daemon %s, but this CLI is %s; %s\n", daemon, cli, fix)
}

// versionFix says how the CLI and the daemon become one version. host is the remote host whose daemon it is, or empty, and home the one a local daemon serves.
func versionFix(cli, daemon Build, host string, home any) string {
	if host != "" {
		if backendrelease.Newer(daemon.Version, cli.Version) {
			return "update this computer with `kaji cluster roll`"
		}
		return fmt.Sprintf("update that host with `kaji cluster roll --host %s`", host)
	}
	command := linkCommand
	// The daemon that answers may serve another home than the default one of this CLI.
	if dir, _ := home.(string); dir != "" {
		if own, err := config.ResolveHomeDir(cmdutil.FlagHome); err == nil && own != dir {
			command += fmt.Sprintf(" --home %q", dir)
		}
	}
	return "`" + command + "` makes them one"
}

// HomeBuild asks the daemon that serves home for its build. It reports false when none answers.
func HomeBuild(ctx context.Context, home string) (Build, bool) {
	inst, ok, err := control.Find(home)
	if err != nil || !ok || !inst.Healthy {
		return Build{}, false
	}
	if b, ok := URLBuild(ctx, home, "ws://"+inst.ListenAddr+"/ws"); ok {
		return b, true
	}
	// It is running but does not let this CLI in; its PID record still names the version.
	return Build{Version: inst.Version}, true
}

// URLBuild asks the daemon at wsURL for its build, with the credential of home when that daemon serves it. It reports false when the daemon does not answer.
func URLBuild(ctx context.Context, home, wsURL string) (Build, bool) {
	cl := client.New(client.Options{URL: wsURL, ClientType: protocol.ClientCLI, AuthToken: config.ReadLocalCredentialForTarget(home, wsURL)}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		return Build{}, false
	}
	defer cl.Close()
	status, err := cl.DaemonStatus(ctx)
	if err != nil {
		return Build{}, false
	}
	return DaemonBuild(status), true
}

// pinnedBinary returns the binary selected for home when the daemon inst runs it.
func pinnedBinary(home string, inst control.Instance) string {
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil || sel.Current.Binary == "" {
		return ""
	}
	t := sel.Current
	if inst.BuildSHA256 != "" && t.SHA256 != "" {
		if inst.BuildSHA256 != t.SHA256 {
			return ""
		}
		return t.Binary
	}
	// Daemons that predate the build hash are recognized by their file.
	a, errA := os.Stat(inst.Executable)
	b, errB := os.Stat(t.Binary)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		return ""
	}
	return t.Binary
}
