//go:build !js

package worktree

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLoadShip(t *testing.T) {
	dir := t.TempDir()
	if got, err := LoadShip(dir); err != nil || got != nil {
		t.Fatalf("no kaji.yaml: %+v, %v", got, err)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("worktree:\n  setup: npm ci\n")
	if got, err := LoadShip(dir); err != nil || got != nil {
		t.Fatalf("no ship section: %+v, %v", got, err)
	}
	write("ship:\n  mode: trunk\n  test_command: go test ./...\n  confirm: false\n")
	got, err := LoadShip(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Mode != protocol.ShipTrunk || got.TestCommand != "go test ./..." || got.Confirms() {
		t.Fatalf("ship = %+v", got)
	}
	write("ship:\n  mode: ftp\n")
	if _, err := LoadShip(dir); err == nil {
		t.Fatal("an unknown ship mode should fail")
	}
}
