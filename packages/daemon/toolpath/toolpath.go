//go:build !js

// Package toolpath completes the PATH of a daemon that was not started from a terminal.
package toolpath

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/nsgo-dev/nsgo-deployer/login"
)

// Augment appends the folders that package managers and the installers of provider CLIs use to this process's PATH, which everything it starts inherits. launchd, systemd and a command over SSH start the daemon without the user's shell profile, which is where those folders are usually added.
// Note: folders that do not exist yet are added as well, see .agents/notes/implemented/bug-fix/2026-12-26-the-daemon-completes-its-path.md.
func Augment() error {
	// It knows Homebrew, /usr/local/bin and ~/.local/bin.
	if err := login.ExtendPath(); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil
	}
	return os.Setenv("PATH", extend(os.Getenv("PATH"), folders(home)))
}

// folders lists where the installers of provider CLIs and the package managers they come from put programs, apart from the folders of login.ExtendPath.
func folders(home string) []string {
	dirs := []string{"bin", ".bun/bin", ".opencode/bin", ".npm-global/bin", ".volta/bin", ".cargo/bin", "go/bin"}
	for i, dir := range dirs {
		dirs[i] = filepath.Join(home, filepath.FromSlash(dir))
	}
	return dirs
}

// extend appends the dirs that path lacks. What path has keeps its order and goes first, so no program that was found before is replaced by another one.
func extend(path string, dirs []string) string {
	have := filepath.SplitList(path)
	for i := range have {
		have[i] = filepath.Clean(have[i])
	}
	for _, dir := range dirs {
		if slices.Contains(have, dir) {
			continue
		}
		have = append(have, dir)
		// An empty entry would mean the current directory.
		if path != "" {
			path += string(os.PathListSeparator)
		}
		path += dir
	}
	return path
}
