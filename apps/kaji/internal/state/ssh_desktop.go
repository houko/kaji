//go:build !js && !ios && !android

package state

import (
	"context"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func startSSHProxy(t sshtunnel.Target) (sshProxy, error) {
	p, err := sshtunnel.Start(t)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// SSHHostsSupported reports whether this build can reach hosts over SSH (it runs the system ssh client).
func SSHHostsSupported() bool { return true }

// runSSHBootstrap sets up kaji on an SSH host with version: it streams the active CLI to hosts of this platform and otherwise uses the daemon's remote_install templates or the official release.
func runSSHBootstrap(ctx context.Context, home, version string, ri protocol.RemoteInstallConfig, t sshtunnel.Target, asService bool, onEvent func(sshtunnel.BootstrapEvent)) error {
	opts := sshtunnel.BootstrapOptions{
		Target:              t,
		Version:             version,
		Service:             asService,
		URLTemplate:         ri.URLTemplate,
		ChecksumURLTemplate: ri.ChecksumURLTemplate,
		Release:             backendrelease.ForHost(home, version),
	}
	if cli := localdaemon.ActiveCLI(home); cli != "" {
		opts.Local, _ = sshtunnel.LocalCLI(cli, version)
	}
	_, err := sshtunnel.Bootstrap(ctx, opts, onEvent)
	return err
}
