//go:build js || ios || android

package state

import (
	"context"
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func startSSHProxy(sshtunnel.Target) (sshProxy, error) {
	return nil, errors.New("SSH hosts need the desktop app")
}

// SSHHostsSupported reports whether this build can reach hosts over SSH (it runs the system ssh client).
func SSHHostsSupported() bool { return false }

func runSSHBootstrap(context.Context, string, string, protocol.RemoteInstallConfig, sshtunnel.Target, bool, func(sshtunnel.BootstrapEvent)) error {
	return &sshtunnel.BootstrapError{Code: sshtunnel.ErrBootstrapUnsupported}
}
