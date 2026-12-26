//go:build !js

package worktree

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// maxManifestBytes bounds how much of a package.json is read for its package manager.
const maxManifestBytes = 1 << 20

// SuggestSetup names the command that installs the dependencies of the checkout in dir, for a new worktree of it; empty when there is nothing to install. It goes by the lockfiles and manifests directly in dir, several ecosystems joined by &&, and keeps to a lockfile where the package manager has a switch for that. shared are the folders new worktrees link to instead of installing.
func SuggestSetup(dir string, shared []string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	files := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			files[e.Name()] = true
		}
	}
	links := func(folder string) bool {
		return slices.ContainsFunc(shared, func(p string) bool {
			return path.Clean(filepath.ToSlash(strings.TrimSpace(p))) == folder
		})
	}
	var commands []string
	if !links("node_modules") {
		commands = append(commands, nodeInstall(dir, files))
	}
	if !links(".venv") {
		commands = append(commands, pythonInstall(files, runtime.GOOS))
	}
	if files["go.mod"] || files["go.work"] {
		commands = append(commands, "go mod download")
	}
	if files["Cargo.toml"] {
		commands = append(commands, "cargo fetch")
	}
	if files["Gemfile"] {
		commands = append(commands, "bundle install")
	}
	if files["composer.json"] && !links("vendor") {
		commands = append(commands, "composer install")
	}
	if files["mix.exs"] && !links("deps") {
		commands = append(commands, "mix deps.get")
	}
	if files["Package.swift"] {
		commands = append(commands, "swift package resolve")
	}
	commands = slices.DeleteFunc(commands, func(c string) bool { return c == "" })
	return strings.Join(commands, " && "), nil
}

// nodeInstall is the install command of the package manager a package.json is used with: that of its lockfile, or the one it names, or npm.
func nodeInstall(dir string, files map[string]bool) string {
	switch {
	case !files["package.json"]:
		return ""
	case files["bun.lock"], files["bun.lockb"]:
		return "bun install --frozen-lockfile"
	case files["pnpm-lock.yaml"]:
		return "pnpm install --frozen-lockfile"
	case files["yarn.lock"]:
		// The switch that keeps to the lockfile differs between Yarn 1 and later ones.
		return "yarn install"
	case files["package-lock.json"], files["npm-shrinkwrap.json"]:
		return "npm ci"
	}
	var manifest struct {
		PackageManager string `json:"packageManager"`
	}
	name := filepath.Join(dir, "package.json")
	if info, err := os.Stat(name); err == nil && info.Mode().IsRegular() && info.Size() <= maxManifestBytes {
		if b, err := os.ReadFile(name); err == nil {
			_ = json.Unmarshal(b, &manifest)
		}
	}
	manager, _, _ := strings.Cut(manifest.PackageManager, "@")
	if slices.Contains([]string{"bun", "pnpm", "yarn"}, manager) {
		return manager + " install"
	}
	return "npm install"
}

// pythonInstall installs into the project's own environment, never into the Python of the system.
func pythonInstall(files map[string]bool, goos string) string {
	switch {
	case files["uv.lock"]:
		return "uv sync"
	case files["poetry.lock"]:
		return "poetry install"
	case files["Pipfile"]:
		return "pipenv install"
	case !files["requirements.txt"]:
		return ""
	case goos == "windows":
		return `python -m venv .venv && .venv\Scripts\pip install -r requirements.txt`
	}
	return "python3 -m venv .venv && .venv/bin/pip install -r requirements.txt"
}
