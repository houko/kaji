//go:build !js && !ios && !android

package state

import (
	"context"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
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

// runSSHBootstrap sets up kaji on an SSH host with this app's version: it streams the bundled CLI to hosts of this platform and otherwise downloads with the local daemon's remote_install templates.
func runSSHBootstrap(ctx context.Context, home string, t sshtunnel.Target, asService bool, onEvent func(sshtunnel.BootstrapEvent)) error {
	opts := sshtunnel.BootstrapOptions{Target: t, Version: server.Version, Service: asService}
	if cli := localdaemon.BundledCLI(); cli != "" {
		opts.Local, _ = sshtunnel.LocalCLI(cli, server.Version)
	}
	if mgr, err := config.Open(home); err == nil {
		ri := mgr.Config().RemoteInstall
		opts.URLTemplate, opts.ChecksumURLTemplate = ri.URLTemplate, ri.ChecksumURLTemplate
	}
	_, err := sshtunnel.Bootstrap(ctx, opts, onEvent)
	return err
}
