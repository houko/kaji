//go:build !js && !ios && !android

package state

import "github.com/yldm/kaji/pkg/sshtunnel"

func startSSHProxy(t sshtunnel.Target) (sshProxy, error) {
	p, err := sshtunnel.Start(t)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// SSHHostsSupported reports whether this build can reach hosts over SSH (it runs the system ssh client).
func SSHHostsSupported() bool { return true }
