//go:build !js

package worktree

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSuggestSetup(t *testing.T) {
	for name, c := range map[string]struct {
		files  map[string]string
		shared []string
		want   string
	}{
		"nothing to install":          {files: map[string]string{"README.md": ""}},
		"a lockfile decides":          {files: map[string]string{"package.json": `{"packageManager":"yarn@4.1.0"}`, "pnpm-lock.yaml": ""}, want: "pnpm install --frozen-lockfile"},
		"npm with a lockfile":         {files: map[string]string{"package.json": "{}", "package-lock.json": "{}"}, want: "npm ci"},
		"the named package manager":   {files: map[string]string{"package.json": `{"packageManager":"pnpm@9.1.0+sha512.abc"}`}, want: "pnpm install"},
		"an unknown package manager":  {files: map[string]string{"package.json": `{"packageManager":"rm -rf x@1"}`}, want: "npm install"},
		"a broken package.json":       {files: map[string]string{"package.json": "{"}, want: "npm install"},
		"a lockfile without manifest": {files: map[string]string{"yarn.lock": ""}},
		"several ecosystems":          {files: map[string]string{"package.json": "{}", "bun.lock": "", "go.work": "", "uv.lock": ""}, want: "bun install --frozen-lockfile && uv sync && go mod download"},
		"linked folders bring theirs": {files: map[string]string{"package.json": "{}", "uv.lock": "", "Cargo.toml": ""}, shared: []string{" node_modules/", "./.venv"}, want: "cargo fetch"},
		"only a folder further down":  {files: map[string]string{"package.json": "{}"}, shared: []string{"web/node_modules"}, want: "npm install"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, body := range c.files {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := SuggestSetup(dir, c.shared); err != nil || got != c.want {
				t.Fatalf("SuggestSetup = %q, %v, want %q", got, err, c.want)
			}
		})
	}
	if got, err := SuggestSetup(filepath.Join(t.TempDir(), "gone"), nil); err == nil {
		t.Fatalf("SuggestSetup of a missing folder = %q", got)
	}
}

func TestPythonInstallKeepsToTheProject(t *testing.T) {
	files := map[string]bool{"requirements.txt": true}
	if got := pythonInstall(files, "linux"); got != "python3 -m venv .venv && .venv/bin/pip install -r requirements.txt" {
		t.Errorf("on Linux: %q", got)
	}
	if got := pythonInstall(files, "windows"); got != `python -m venv .venv && .venv\Scripts\pip install -r requirements.txt` {
		t.Errorf("on Windows: %q", got)
	}
}
