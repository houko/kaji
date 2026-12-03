//go:build !js && !windows

package git

import "os"

// linkDirectory points link at the directory target with a symlink.
func linkDirectory(target, link string) error { return os.Symlink(target, link) }

// isLinkMode reports whether a Lstat mode is a link that removal unlinks without touching its target.
func isLinkMode(mode os.FileMode) bool { return mode&os.ModeSymlink != 0 }
