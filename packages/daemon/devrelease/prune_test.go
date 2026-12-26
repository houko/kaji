//go:build unix && !ios && !android

package devrelease

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain lets a copy of the test binary stand in for a worker that runs from an installed version.
func TestMain(m *testing.M) {
	if os.Getenv("KAJI_TEST_SLEEP") == "1" {
		time.Sleep(time.Minute)
		return
	}
	os.Exit(m.Run())
}

func TestPruneVersionsKeepsWhatIsNeeded(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	builds := filepath.Join(home, "daemon-builds")
	old := time.Now().Add(-48 * time.Hour)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	age := func(path string) {
		t.Helper()
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	install := func(data []byte, elem ...string) string {
		t.Helper()
		path := filepath.Join(elem...)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o700); err != nil {
			t.Fatal(err)
		}
		age(path)
		age(filepath.Dir(path))
		return path
	}
	cli := []byte("cli")
	current := install(cli, builds, "downloads", "v0.1.0.9", "kaji-cli")
	previous := install(cli, builds, "versions", strings.Repeat("a", 64), "kaji-cli")
	busy := install(program, builds, "downloads", "v0.1.0.2", "kaji-cli")
	fresh := install(cli, builds, "downloads", "v0.2.0.0", "kaji-cli")
	if err := os.Chtimes(fresh, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	forHosts := install(cli, builds, "downloads", "v0.1.0.8", "linux-amd64", "kaji-cli")
	linked := install(cli, home, "server", "0.1.0.7", "kaji")
	command := install(cli, builds, "versions", "0.2.0.170-0123456789ab", "kaji-cli")
	t.Setenv("HOME", t.TempDir())
	link, err := CLILink()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(command, link); err != nil {
		t.Fatal(err)
	}
	foreign := install(cli, builds, "downloads", "v0.1.0.3", "kaji-cli")
	install(cli, builds, "downloads", "v0.1.0.3", "notes.txt")
	unused := []string{
		filepath.Dir(install(cli, builds, "versions", strings.Repeat("b", 64), "kaji-cli")),
		filepath.Dir(install(cli, builds, "downloads", "v0.1.0.1", "kaji-cli")),
		filepath.Dir(install(cli, builds, "downloads", "v0.1.0.4", "linux-arm64", "kaji-cli")),
		filepath.Dir(install(cli, home, "server", "0.1.0.1", "kaji")),
	}
	install(cli, builds, "versions", strings.Repeat("b", 64), "release.json")
	if err := os.MkdirAll(filepath.Join(home, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linked, filepath.Join(home, "bin", "kaji")); err != nil {
		t.Fatal(err)
	}
	if err := SaveDaemonSelection(home, DaemonSelection{Current: DaemonTarget{Binary: current}, Previous: DaemonTarget{ID: strings.Repeat("a", 64)}}); err != nil {
		t.Fatal(err)
	}
	worker := exec.Command(busy)
	worker.Env = append(os.Environ(), "KAJI_TEST_SLEEP=1")
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { _ = worker.Process.Kill(); _ = worker.Wait() }
	defer stop()

	removed, err := PruneVersions(context.Background(), home, "0.1.0.8")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(removed)
	slices.Sort(unused)
	if !slices.Equal(removed, unused) {
		t.Fatalf("removed %v, want %v", removed, unused)
	}
	for _, path := range []string{current, previous, busy, fresh, forHosts, linked, command, foreign} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("a needed version is gone: %v", err)
		}
	}
	for _, dir := range unused {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", dir, err)
		}
	}

	// The version goes once its last worker ended.
	stop()
	removed, err = PruneVersions(context.Background(), home, "0.1.0.8")
	if err != nil || !slices.Equal(removed, []string{filepath.Dir(busy)}) {
		t.Fatalf("after the worker ended: removed %v, %v", removed, err)
	}
}
