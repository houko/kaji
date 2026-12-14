//go:build labintegration && !js && !ios && !android

package localbuild

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Use the same committed checkout, compiler, app and private daemon as the desktop action.
func TestDesktopTrial(t *testing.T) {
	ctx := t.Context()
	target, err := Inspect(ctx, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	built, err := m.Build(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := m.Prepare(Selection{}, built)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "go", "version", "-m", plan.executable).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "core.appID=dev.yldm.kaji") {
		t.Fatalf("missing launcher identity: %v", err)
	}
	if got, err := m.Load(); err != nil || got != (Selection{}) {
		t.Fatalf("trial activated: %+v %v", got, err)
	}
	if err := os.Rename(plan.executable, filepath.Join(m.Root, "unavailable")); err != nil {
		t.Fatal(err)
	}
	if err = m.Start(plan, "server", "agent"); err == nil {
		t.Fatal("missing executable started")
	}
	if got, err := m.Load(); err != nil || got != (Selection{}) {
		t.Fatalf("failed restart changed the selection: %+v %v", got, err)
	}
}
