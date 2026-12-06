package terminal

import (
	_ "embed"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed shellintegration/zsh/.zshenv
var zshIntegrationEnv []byte

//go:embed shellintegration/zsh/kaji-integration.zsh
var zshIntegrationScript []byte

// prepareZshIntegration writes the zsh integration into dir and returns it, as Paseo's prepareZshShellIntegrationRuntimeDir.
func prepareZshIntegration(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	if err := writeFileAtomic(filepath.Join(dir, ".zshenv"), zshIntegrationEnv, 0o600); err != nil {
		return "", err
	}
	if err := writeFileAtomic(filepath.Join(dir, "kaji-integration.zsh"), zshIntegrationScript, 0o600); err != nil {
		return "", err
	}
	return dir, nil
}

// shellIntegrationEnv returns the environment that loads Kaji's shell integration into shell, empty for shells without one. env is the environment the shell would otherwise get, whose ZDOTDIR the integration restores.
func shellIntegrationEnv(shell string, env []string, stateDir string) []string {
	if strings.TrimSuffix(filepath.Base(shell), ".exe") != "zsh" {
		return nil
	}
	base := stateDir
	if base == "" {
		base = filepath.Join(os.TempDir(), "kaji-"+strconv.Itoa(os.Getuid()))
	}
	dir, err := prepareZshIntegration(filepath.Join(base, "shell-integration", "zsh"))
	if err != nil {
		return nil
	}
	original := os.Getenv("ZDOTDIR")
	if v, ok := lookupEnv(env, "ZDOTDIR"); ok {
		original = v
	}
	return []string{"KAJI_ZSH_ZDOTDIR=" + original, "ZDOTDIR=" + dir}
}

// lookupEnv finds key in a KEY=VALUE list, the last entry winning as exec does.
func lookupEnv(env []string, key string) (string, bool) {
	val, found := "", false
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			val, found = v, true
		}
	}
	return val, found
}

// writeFileAtomic writes data to path through a temporary file in the same directory, so readers never see a partial file.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if cur, err := os.ReadFile(path); err == nil && string(cur) == string(data) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}
