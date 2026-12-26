//go:build !js

package cloud

import (
	"os"
	"path/filepath"
)

// layerFiles tell the language of a repository by the files in its root folder. The first match wins: a package.json often only holds tools beside a program in another language, so Node comes last.
var layerFiles = []struct {
	layer string
	files []string
}{
	{"go", []string{"go.work", "go.mod"}},
	{"rust", []string{"Cargo.toml", "rust-toolchain.toml"}},
	{"python", []string{"pyproject.toml", "uv.lock", "requirements.txt", "setup.py"}},
	{"node", []string{"package.json", "pnpm-workspace.yaml"}},
}

// detectLayer returns the image layer for the language of a repository and the file that shows it, or "" when nothing does.
func detectLayer(dir string) (layer, file string) {
	if dir == "" {
		return "", ""
	}
	for _, l := range layerFiles {
		for _, file := range l.files {
			if info, err := os.Stat(filepath.Join(dir, file)); err == nil && info.Mode().IsRegular() {
				return l.layer, file
			}
		}
	}
	return "", ""
}
