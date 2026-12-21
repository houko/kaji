//go:build !js && !ios && !android

package localdaemon

import (
	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// Running returns the WebSocket URL of a live daemon that holds homeDir's instance lock, or "" when none does.
func Running(homeDir string) string {
	home, err := config.ResolveHomeDir(homeDir)
	if err != nil {
		return ""
	}
	rec, ok := config.RunningDaemon(home)
	if !ok || rec.ListenAddr == "" {
		return ""
	}
	return "ws://" + rec.ListenAddr + "/ws"
}

// LocalCredential returns the owner credential published by the daemon in homeDir when target addresses that daemon.
func LocalCredential(homeDir, target string) string {
	home, err := config.ResolveHomeDir(homeDir)
	if err != nil {
		return ""
	}
	return config.ReadLocalCredentialForTarget(home, target)
}
