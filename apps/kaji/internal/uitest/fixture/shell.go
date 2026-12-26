//go:build !js

package fixture

import (
	"os"
	"path/filepath"
	"testing"
)

// QuietShell gives the daemon's terminals a shell without user config, history or machine name in the prompt: a zsh with a config folder of its own, which Kaji's shell integration restores, or sh with a prompt that ends the same where zsh is not installed, as on most Linux systems.
func QuietShell(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Setenv("SHELL", "/bin/sh")
		t.Setenv("ENV", "")
		t.Setenv("PS1", "demo % ")
		return
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte("PROMPT='%1~ %# '\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZDOTDIR", dir)
	t.Setenv("SHELL", "/bin/zsh")
	// The zshrc of Debian and Ubuntu sets up completion, which asks a question that takes the first keys where its folders are writable by others.
	t.Setenv("skip_global_compinit", "1")
}
