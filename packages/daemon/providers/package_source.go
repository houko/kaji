//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Addresses of the package registries, which tests replace.
var (
	npmRegistryURL     = "https://registry.npmjs.org/"
	pypiURL            = "https://pypi.org/pypi/"
	homebrewFormulaURL = "https://formulae.brew.sh/api/formula/"
)

// packageSource is the package manager that installed a program, for the agents that have no updater of their own or do not say what their newest release is.
type packageSource struct {
	manager string // "npm", "uv", "pipx", "brew" or "cask"
	name    string
	// root is the folder the manager works in: npm's prefix, or Homebrew's.
	root string
}

// Where each manager puts the files of a package. npm's own tree is <prefix>/lib/node_modules; other trees, as those of pnpm or a version manager's plugin, belong to a program that has to update them itself.
var (
	npmPackagePath  = regexp.MustCompile(`^(.+?)/lib/node_modules/((?:@[^/]+/)?[^/]+)/`)
	uvPackagePath   = regexp.MustCompile(`/uv/tools/([^/]+)/`)
	pipxPackagePath = regexp.MustCompile(`/pipx/venvs/([^/]+)/`)
	brewPackagePath = regexp.MustCompile(`^(.+?)/(Cellar|Caskroom)/([^/]+)/`)
	// misePackagePath is a mise install of one npm package, whose folder is named for the version in it.
	misePackagePath = regexp.MustCompile(`/mise/installs/npm-`)
)

// commandRunners start another program, which is the one the user knows as the agent, so where the runner comes from says nothing about it.
var commandRunners = []string{"npx", "npm", "pnpm", "pnpx", "yarn", "bunx", "bun", "deno", "node", "uvx", "uv", "pipx", "python", "python3", "docker", "podman", "ssh", "env", "sh", "bash", "zsh"}

// packageSourceOf finds the package manager behind the program at bin.
func packageSourceOf(bin string) (packageSource, bool) {
	if slices.Contains(commandRunners, filepath.Base(bin)) {
		return packageSource{}, false
	}
	path := bin
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		path = real
	}
	path = filepath.ToSlash(path)
	if m := npmPackagePath.FindStringSubmatch(path); m != nil && !misePackagePath.MatchString(path) {
		return packageSource{manager: "npm", name: m[2], root: m[1]}, true
	}
	if m := uvPackagePath.FindStringSubmatch(path); m != nil {
		return packageSource{manager: "uv", name: m[1]}, true
	}
	if m := pipxPackagePath.FindStringSubmatch(path); m != nil {
		return packageSource{manager: "pipx", name: m[1]}, true
	}
	if m := brewPackagePath.FindStringSubmatch(path); m != nil {
		s := packageSource{manager: "brew", name: m[3], root: m[1]}
		if m[2] == "Caskroom" {
			s.manager = "cask"
		}
		return s, true
	}
	return packageSource{}, false
}

// latest asks the package registry for the newest release.
func (s packageSource) latest(ctx context.Context) (string, error) {
	switch s.manager {
	case "npm":
		// A scope keeps its slash escaped, as in @google%2Fgemini-cli.
		return fetchReleaseField(ctx, npmRegistryURL+url.PathEscape(s.name)+"/latest", "version")
	case "cask":
		return fetchHomebrewCaskVersion(ctx, s.name)
	case "brew":
		var body struct {
			Versions struct{ Stable string }
		}
		err := fetchReleaseJSON(ctx, homebrewFormulaURL+url.PathEscape(s.name)+".json", &body)
		return body.Versions.Stable, err
	}
	var body struct {
		Info struct{ Version string }
	}
	err := fetchReleaseJSON(ctx, pypiURL+url.PathEscape(s.name)+"/json", &body)
	return body.Info.Version, err
}

func fetchReleaseJSON(ctx context.Context, u string, into any) error {
	b, err := fetchRelease(ctx, u)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}

// updateCommand is the manager's own command for the package, run by the copy of the manager that belongs to the install.
func (s packageSource) updateCommand(ctx context.Context) (*exec.Cmd, error) {
	program, args := s.manager, []string{"tool", "upgrade", s.name}
	switch s.manager {
	case "npm":
		args = []string{"install", "--global", "--prefix", s.root, s.name + "@latest"}
	case "pipx":
		args = []string{"upgrade", s.name}
	case "brew":
		args = []string{"upgrade", s.name}
	case "cask":
		program, args = "brew", []string{"upgrade", "--cask", s.name}
	}
	bin := ""
	if s.root != "" {
		bin = filepath.Join(s.root, "bin", program)
	}
	if info, err := os.Stat(bin); bin == "" || err != nil || info.IsDir() {
		var ok bool
		if bin, ok = lookupBinary(program, ""); !ok {
			return nil, fmt.Errorf("%s was installed with %s, which is not found on this computer", s.name, program)
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	// npm is a script that looks for node on PATH, which lies beside it.
	cmd.Env = prependPath(os.Environ(), filepath.Dir(bin))
	return cmd, nil
}

// check compares the installed release with the registry's.
func (s packageSource) check(ctx context.Context, installed string) protocol.ProviderUpdateCheck {
	latest, err := s.latest(ctx)
	if err != nil {
		return protocol.ProviderUpdateCheck{Status: "unknown", Message: err.Error()}
	}
	return compareWithLatestRelease(installed, latest)
}
