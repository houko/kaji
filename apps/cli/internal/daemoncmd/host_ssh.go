//go:build !js

package daemoncmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// bootstrapTimeout bounds one SSH host setup, a download on a slow link included.
const bootstrapTimeout = 10 * time.Minute

// NewVersionCmd prints the CLI's version and platform; SSH host setup reads it on the remote host as `kaji version --json`.
func NewVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the kaji version",
		RunE: func(cmd *cobra.Command, args []string) error {
			sum, err := server.ExecutableSHA256()
			if err != nil {
				return err
			}
			b := cliBuild()
			v := map[string]any{"version": b.Version, "channel": b.Channel, "commit": b.Commit, "os": runtime.GOOS, "arch": runtime.GOARCH, "protocol": protocol.ProtocolVersion, "minProtocol": protocol.MinProtocolVersion, "sha256": sum}
			cmdutil.PrintOutput(v, func() { fmt.Printf("kaji %s %s/%s\n", b, runtime.GOOS, runtime.GOARCH) })
			return nil
		},
	}
}

// sshTargetFlags are the SSH host options shared by `host install` and `host add --ssh`.
type sshTargetFlags struct {
	sshPort, daemonPort int
}

func (f *sshTargetFlags) register(cmd *cobra.Command) {
	cmd.Flags().IntVar(&f.sshPort, "ssh-port", 0, "SSH port (default from ssh config, 22)")
	cmd.Flags().IntVar(&f.daemonPort, "daemon-port", 0, "Remote daemon port (default 6767)")
}

func (f *sshTargetFlags) target(raw string) (sshtunnel.Target, error) {
	t, err := sshtunnel.ParseURI(raw)
	if err != nil {
		return t, err
	}
	if f.sshPort != 0 {
		t.SSHPort = f.sshPort
	}
	if f.daemonPort != 0 {
		t.DaemonPort = f.daemonPort
	}
	return t.Normalize()
}

// runSSHBootstrap installs, updates and starts kaji on an SSH host, streaming this CLI when the host has the same platform and otherwise using config.yaml's remote_install templates or the official release. A newer kaji on the host stays unless downgrade is set.
func runSSHBootstrap(t sshtunnel.Target, asService, force, downgrade bool) error {
	if err := cmdutil.ValidateStreamFormat("installing kaji on a host"); err != nil {
		return err
	}
	mgr, err := config.Open(cmdutil.FlagHome)
	if err != nil {
		return err
	}
	ri := mgr.Config().RemoteInstall
	opts := sshtunnel.BootstrapOptions{Target: t, Version: server.Version, URLTemplate: ri.URLTemplate, ChecksumURLTemplate: ri.ChecksumURLTemplate, Release: backendrelease.ForHost(cmdutil.FlagHome, server.Version), Service: asService, Force: force}
	if !downgrade {
		opts.Downgrade = backendrelease.Downgrade
	}
	if exe, err := os.Executable(); err == nil {
		opts.Local, _ = sshtunnel.LocalCLI(exe, server.Version)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, bootstrapTimeout)
	defer cancel()
	jsonOut := cmdutil.OutputFormat() == cmdutil.FormatJSON
	_, err = sshtunnel.Bootstrap(ctx, opts, func(ev sshtunnel.BootstrapEvent) {
		if jsonOut {
			b, _ := json.Marshal(ev)
			fmt.Println(string(b))
			return
		}
		switch ev.Kind {
		case "progress":
			fmt.Println("→ " + ev.Message)
		case "ready":
			fmt.Printf("Kaji %s is running on %s (daemon port %d)\n", ev.Message, t.Host, t.DaemonPort)
		case "log":
			fmt.Println("  " + ev.Message)
		}
	})
	return err
}

// newHostInstallCmd installs or upgrades kaji on an SSH host and starts its daemon (Cindy installer.ts, Orca ssh-host-server-on-connect.ts).
func newHostInstallCmd() *cobra.Command {
	var tf sshTargetFlags
	var asService, force, downgrade bool
	cmd := &cobra.Command{
		Use:   "install <ssh-host>",
		Short: "Install or upgrade kaji on an SSH host and start its daemon (ssh config alias, [user@]host or ssh:// URI)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := tf.target(args[0])
			if err != nil {
				return err
			}
			return runSSHBootstrap(t, asService, force, downgrade)
		},
	}
	tf.register(cmd)
	cmd.Flags().BoolVar(&asService, "service", false, "Run the remote daemon as a launchd/systemd user service")
	cmd.Flags().BoolVar(&force, "force", false, "Upgrade even when that interrupts work the remote daemon runs")
	cmd.Flags().BoolVar(&downgrade, "downgrade", false, "Replace a newer kaji on the host with this version")
	return cmd
}
