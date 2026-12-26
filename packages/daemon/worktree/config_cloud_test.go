//go:build !js

package worktree

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadCloudLayers(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
		from  string
		err   string
	}{
		"found":        {files: map[string]string{"go.work": "", "go.mod": "", "package.json": "{}"}, want: []string{"go", "node"}, from: "found go.work, package.json"},
		"nothing":      {from: "no go.mod"},
		"kaji.yaml":    {files: map[string]string{"go.mod": "", "kaji.yaml": "cloud:\n  layers: [rust]\n"}, want: []string{"rust"}, from: "kaji.yaml"},
		"none on file": {files: map[string]string{"go.mod": "", "kaji.yaml": "cloud:\n  layers: []\n"}, from: "kaji.yaml"},
		"other part":   {files: map[string]string{"go.mod": "", "kaji.yaml": "ship:\n  mode: trunk\n"}, want: []string{"go"}, from: "found go.mod"},
		"unknown":      {files: map[string]string{"kaji.yaml": "cloud:\n  layers: [emacs]\n"}, err: "emacs"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, body := range c.files {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			layers, from, err := LoadCloudLayers(dir)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || !slices.Equal(layers, c.want) || !strings.HasPrefix(from, c.from) {
				t.Fatalf("layers = %v from %q, %v", layers, from, err)
			}
		})
	}
}
