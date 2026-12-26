//go:build !js && !ios && !android

// Package cliinstall puts the kaji CLI the desktop app bundles on the user's PATH, as Paseo's desktop cli-install integration does: a symlink in ~/.local/bin (a .cmd trampoline on Windows) and, when needed, a PATH line in the shell rc file.
package cliinstall

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Status describes the kaji command on PATH.
type Status struct {
	// Available is false when this build ships no CLI that can be linked (development builds, AppImages).
	Available bool `json:"available"`
	// Installed means something exists at Target.
	Installed bool `json:"installed"`
	// Owned means Target is the link or trampoline this app installs.
	Owned  bool   `json:"owned"`
	Target string `json:"target"`
	Source string `json:"source,omitempty"`
	// ShellUpdated is set by Install when it added ~/.local/bin to a shell rc file.
	ShellUpdated bool   `json:"shellUpdated,omitempty"`
	RCFile       string `json:"rcFile,omitempty"`
}

// Env abstracts the process facts the installer reads, for tests.
type Env struct {
	Home    string
	Source  string // the bundled CLI; empty when unavailable
	GOOS    string
	Shell   string
	PathEnv string
}

// CurrentEnv reads the real environment; source is the bundled CLI path (empty when none).
func CurrentEnv(source string) Env {
	home, _ := os.UserHomeDir()
	if os.Getenv("APPIMAGE") != "" {
		// An AppImage's files live under a mount point that changes every launch, so a link into it would dangle.
		source = ""
	}
	return Env{Home: home, Source: source, GOOS: runtime.GOOS, Shell: os.Getenv("SHELL"), PathEnv: os.Getenv("PATH")}
}

func (e Env) localBin() string { return filepath.Join(e.Home, ".local", "bin") }

func (e Env) target() string {
	if e.GOOS == "windows" {
		return filepath.Join(e.localBin(), "kaji.cmd")
	}
	return filepath.Join(e.localBin(), "kaji")
}

// trampoline is the Windows .cmd that forwards to the bundled CLI.
func trampoline(source string) string {
	return strings.Join([]string{
		"@echo off",
		`set "BUNDLED_CLI=` + source + `"`,
		`if not exist "%BUNDLED_CLI%" (`,
		`  echo Kaji CLI not found at %BUNDLED_CLI% - is Kaji installed? 1>&2`,
		`  exit /b 1`,
		`)`,
		`"%BUNDLED_CLI%" %*`,
		`exit /b %errorlevel%`,
	}, "\r\n")
}

// GetStatus reports whether the kaji command is installed and whether this app owns it.
func GetStatus(e Env) Status {
	st := Status{Available: e.Source != "", Target: e.target(), Source: e.Source}
	if _, err := os.Lstat(st.Target); err == nil {
		st.Installed = true
		st.Owned = e.owns(st.Target)
	}
	return st
}

func (e Env) owns(target string) bool {
	if e.Source == "" {
		return false
	}
	if e.GOOS == "windows" {
		b, err := os.ReadFile(target)
		return err == nil && string(b) == trampoline(e.Source)
	}
	link, err := os.Readlink(target)
	return err == nil && link == e.Source
}

// Install links the bundled CLI to ~/.local/bin/kaji, replacing whatever is there, and adds ~/.local/bin to the shell rc PATH when missing.
func Install(e Env) (Status, error) {
	if e.Source == "" {
		return GetStatus(e), errors.New("this build of Kaji has no command-line tool to install")
	}
	if err := os.MkdirAll(e.localBin(), 0o755); err != nil {
		return GetStatus(e), err
	}
	target := e.target()
	if _, err := os.Lstat(target); err == nil {
		if err := os.Remove(target); err != nil {
			return GetStatus(e), err
		}
	}
	var err error
	if e.GOOS == "windows" {
		err = os.WriteFile(target, []byte(trampoline(e.Source)), 0o644)
	} else {
		err = os.Symlink(e.Source, target)
	}
	if err != nil {
		return GetStatus(e), err
	}
	st := GetStatus(e)
	st.ShellUpdated, st.RCFile, err = ensurePathInShellRC(e)
	return st, err
}

// Uninstall removes ~/.local/bin/kaji only when this app installed it, so a kaji the user put there another way survives. The rc PATH line stays: other tools in ~/.local/bin rely on it.
func Uninstall(e Env) (Status, error) {
	target := e.target()
	if e.owns(target) {
		if err := os.Remove(target); err != nil {
			return GetStatus(e), err
		}
	} else if _, err := os.Lstat(target); err == nil {
		return GetStatus(e), errors.New("~/.local/bin/kaji was not installed by this app; remove it yourself")
	}
	return GetStatus(e), nil
}

type rcInfo struct {
	file       string
	exportLine string
}

func detectRC(e Env) *rcInfo {
	if e.GOOS == "windows" || e.Shell == "" {
		return nil
	}
	switch filepath.Base(e.Shell) {
	case "zsh":
		// Unlike .zshrc, zsh also reads it for scripts and for commands over SSH.
		return &rcInfo{file: filepath.Join(e.Home, ".zshenv"), exportLine: `export PATH="$HOME/.local/bin:$PATH"`}
	case "bash":
		file := filepath.Join(e.Home, ".bashrc")
		if e.GOOS == "darwin" {
			file = filepath.Join(e.Home, ".bash_profile")
		}
		return &rcInfo{file: file, exportLine: `export PATH="$HOME/.local/bin:$PATH"`}
	case "fish":
		return &rcInfo{file: filepath.Join(e.Home, ".config", "fish", "config.fish"), exportLine: "fish_add_path $HOME/.local/bin"}
	}
	return nil
}

func pathHasLocalBin(e Env) bool {
	if e.PathEnv == "" {
		return false
	}
	localBin := e.localBin()
	if strings.IndexByte(e.PathEnv, '"') >= 0 {
		for _, p := range filepath.SplitList(e.PathEnv) {
			if p == localBin || p == "~/.local/bin" {
				return true
			}
		}
		return false
	}
	rest := e.PathEnv
	for {
		var entry string
		if i := strings.IndexByte(rest, os.PathListSeparator); i >= 0 {
			entry = rest[:i]
			rest = rest[i+1:]
		} else {
			entry = rest
			rest = ""
		}
		if entry == localBin || entry == "~/.local/bin" {
			return true
		}
		if rest == "" {
			return false
		}
	}
}

// ensurePathInShellRC appends ~/.local/bin to the shell rc PATH unless PATH or the rc file already mentions it.
func ensurePathInShellRC(e Env) (bool, string, error) {
	if pathHasLocalBin(e) {
		return false, "", nil
	}
	rc := detectRC(e)
	if rc == nil {
		return false, "", nil
	}
	if b, err := os.ReadFile(rc.file); err == nil && strings.Contains(string(b), ".local/bin") {
		return false, rc.file, nil
	}
	if err := os.MkdirAll(filepath.Dir(rc.file), 0o755); err != nil {
		return false, rc.file, err
	}
	f, err := os.OpenFile(rc.file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return false, rc.file, err
	}
	defer f.Close()
	if _, err := f.WriteString("\n# Added by Kaji\n" + rc.exportLine + "\n"); err != nil {
		return false, rc.file, err
	}
	return true, rc.file, nil
}
