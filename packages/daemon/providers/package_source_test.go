//go:build unix

package providers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPackageSourceOf(t *testing.T) {
	for _, c := range []struct {
		path string
		want packageSource
	}{
		{"/opt/homebrew/lib/node_modules/@google/gemini-cli/dist/index.js", packageSource{"npm", "@google/gemini-cli", "/opt/homebrew"}},
		{"/home/u/.nvm/versions/node/v24.1.0/lib/node_modules/@qwen-code/qwen-code/cli.js", packageSource{"npm", "@qwen-code/qwen-code", "/home/u/.nvm/versions/node/v24.1.0"}},
		{"/usr/lib/node_modules/outer/node_modules/inner/cli.js", packageSource{"npm", "outer", "/usr"}},
		{"/home/u/.local/share/uv/tools/kimi-cli/bin/kimi", packageSource{manager: "uv", name: "kimi-cli"}},
		{"/home/u/.local/pipx/venvs/vibe/bin/vibe", packageSource{manager: "pipx", name: "vibe"}},
		{"/opt/homebrew/Cellar/goose/1.2.3/bin/goose", packageSource{"brew", "goose", "/opt/homebrew"}},
		{"/opt/homebrew/Caskroom/droid/1.2.3/droid", packageSource{"cask", "droid", "/opt/homebrew"}},
		// The folders of these carry the version, or belong to a manager Kaji does not run.
		{"/home/u/.local/share/mise/installs/npm-google-gemini-cli/1.0.0/lib/node_modules/@google/gemini-cli/index.js", packageSource{}},
		{"/home/u/.local/share/pnpm/global/5/.pnpm/x@1.0.0/node_modules/x/cli.js", packageSource{}},
		// npx starts an agent, but is no agent.
		{"/opt/homebrew/lib/node_modules/npm/bin/npx", packageSource{}},
		{"/usr/local/bin/cursor-agent", packageSource{}},
	} {
		if got, ok := packageSourceOf(c.path); got != c.want || ok != (c.want != packageSource{}) {
			t.Errorf("%s comes from %+v, want %+v", c.path, got, c.want)
		}
	}
}

// TestUpdateWithThePackageManager updates an agent that has no updater of its own and was installed with npm.
func TestUpdateWithThePackageManager(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/@google%2Fgemini-cli/latest" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"version":"0.21.0"}`)
	}))
	t.Cleanup(registry.Close)
	old := npmRegistryURL
	npmRegistryURL = registry.URL + "/"
	t.Cleanup(func() { npmRegistryURL = old })

	prefix, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pkg, bin := filepath.Join(prefix, "lib", "node_modules", "@google", "gemini-cli"), filepath.Join(prefix, "bin")
	for _, dir := range []string{pkg, bin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(pkg, "version"), "0.20.0")
	write(filepath.Join(pkg, "index.js"), "#!/bin/sh\ncat '"+pkg+"/version'\n")
	if err := os.Symlink(filepath.Join(pkg, "index.js"), filepath.Join(bin, "gemini")); err != nil {
		t.Fatal(err)
	}
	npm := filepath.Join(bin, "npm")
	write(npm, "#!/bin/sh\nexit 3\n")

	program := filepath.Join(bin, "gemini")
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		"gemini":      {BinaryPath: program},
		"gemini-work": {Extends: "gemini", Label: "Gemini at work", BinaryPath: program},
	}})
	check, err := r.CheckUpdate(t.Context(), "gemini", false)
	if err != nil || check.Status != "available" || check.LatestVersion != "0.21.0" || !check.CanUpdate {
		t.Fatalf("check = %+v, %v", check, err)
	}
	if got := r.SharedProgram("gemini"); len(got) != 2 {
		t.Errorf("the program is shared by %v", got)
	}
	outdated := func(when string, want int) {
		t.Helper()
		var got []string
		for _, p := range protocol.OutdatedProviders(r.Snapshots(t.Context())) {
			got = append(got, p.Provider)
		}
		if len(got) != want {
			t.Errorf("%s the outdated agents are %v, want %d", when, got, want)
		}
	}
	outdated("before the update", 1)
	if _, err := r.UpdateProvider(t.Context(), "gemini"); err == nil {
		t.Error("npm failed, the update did not")
	}
	outdated("after an update that failed", 1)
	write(npm, "#!/bin/sh\necho \"npm $*\"\nprintf 0.21.0 > '"+pkg+"/version'\n")
	res, err := r.UpdateProvider(t.Context(), "gemini")
	if err != nil || res.Version != "0.21.0" {
		t.Fatalf("update = %+v, %v", res, err)
	}
	if want := "npm install --global --prefix " + prefix + " @google/gemini-cli@latest"; strings.TrimSpace(res.Output) != want {
		t.Errorf("ran %q, want %q", res.Output, want)
	}
	if check, err = r.CheckUpdate(t.Context(), "gemini", false); err != nil || check.Status != "current" {
		t.Errorf("after the update: %+v, %v", check, err)
	}
	outdated("after the update", 0)
}
