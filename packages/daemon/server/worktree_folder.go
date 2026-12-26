//go:build !js

package server

import (
	"fmt"
	"os"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// worktreeRoot is the folder new worktrees go to, "" for beside their repository.
func (d *Daemon) worktreeRoot() string {
	return expandHome(strings.TrimSpace(d.cfgMgr.Config().Worktrees.Root))
}

// checkWorktreeFolder makes the folder and writes to it once, so that one on a disk that is missing or read-only is refused when it is chosen and not when the next session starts.
func checkWorktreeFolder(c protocol.WorktreesConfig) error {
	root := expandHome(strings.TrimSpace(c.Root))
	if root == "" {
		return nil
	}
	if err := c.Validate(); err != nil {
		return err
	}
	err := os.MkdirAll(root, 0o755)
	if err == nil {
		var probe *os.File
		if probe, err = os.CreateTemp(root, ".kaji-*"); err == nil {
			_ = probe.Close()
			err = os.Remove(probe.Name())
		}
	}
	if err != nil {
		return fmt.Errorf("worktrees cannot go to %s: %w", root, err)
	}
	return nil
}
