//go:build !js

package fixture

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// SeedSessionHistory points HOME at a temporary folder holding Claude Code sessions for two demo folders, so project suggestions show demo data rather than the machine's own history.
func SeedSessionHistory(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for name, sessions := range map[string]int{"tetris-clone": 3, "blog": 1} {
		dir := filepath.Join(home, "src", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		store := filepath.Join(home, ".claude", "projects", "-src-"+name)
		if err := os.MkdirAll(store, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < sessions; i++ {
			line := fmt.Sprintf(`{"type":"user","cwd":%q,"message":{"role":"user","content":"Session %d"}}`, dir, i+1)
			if err := os.WriteFile(filepath.Join(store, fmt.Sprintf("%s-%d.jsonl", name, i)), []byte(line+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
