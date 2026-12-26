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

	planned, err := prunedDirs(home, true)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := prunedDirs(home, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(planned, removed) {
		t.Fatalf("a dry run says %v, but %v went", planned, removed)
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
	removed, err = prunedDirs(home, false)
	if err != nil || !slices.Equal(removed, []string{filepath.Dir(busy)}) {
		t.Fatalf("after the worker ended: removed %v, %v", removed, err)
	}
}

func prunedDirs(home string, dryRun bool) ([]string, error) {
	pruned, err := PruneVersions(context.Background(), home, "0.1.0.8", dryRun)
	var dirs []string
	for _, v := range pruned {
		dirs = append(dirs, v.Dir)
	}
	return dirs, err
}

// Twenty-eight versions that were installed within a day once took 3.7 GB, because each of them was kept for a day.
func TestPruneVersionsOfABusyDay(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	store := Store{Root: filepath.Join(home, "daemon-builds")}
	install := func(id string, age time.Duration) string {
		t.Helper()
		bin := Binary(store.Release(id), "kaji-cli")
		if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, []byte("cli"), 0o700); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		for _, path := range []string{bin, filepath.Dir(bin)} {
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
		}
		return bin
	}
	for i := range 25 {
		install("old-"+strings.Repeat("x", i+1), 20*time.Hour-time.Duration(i)*time.Minute)
	}
	previous, current := install("previous", 5*time.Hour), install("current", 4*time.Hour)
	next := install("next", 2*time.Hour)
	if err := SaveDaemonSelection(home, DaemonSelection{Current: DaemonTarget{Binary: current}, Previous: DaemonTarget{Binary: previous}}); err != nil {
		t.Fatal(err)
	}
	removed, err := PruneVersions(context.Background(), home, "0.1.0.8", false)
	if err != nil || len(removed) != 25 || removed[0].Bytes != 3 || removed[0].Download {
		t.Fatalf("removed %d versions, want 25: %+v, %v", len(removed), removed, err)
	}
	for _, path := range []string{previous, current, next} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("a needed version is gone: %v", err)
		}
	}
	// Once a newer one is selected, the version that was the next one before is not waited for.
	newer := install("newer", 90*time.Minute)
	if err := SaveDaemonSelection(home, DaemonSelection{Current: DaemonTarget{Binary: newer}, Previous: DaemonTarget{Binary: current}}); err != nil {
		t.Fatal(err)
	}
	if removed, err = PruneVersions(context.Background(), home, "0.1.0.8", false); err != nil || len(removed) != 2 {
		t.Fatalf("removed %+v, %v; want previous and next", removed, err)
	}
}

// A daemon that was not started from its store has no selection, which must not cost it every version.
func TestPruneVersionsWithoutASelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	store := Store{Root: filepath.Join(home, "daemon-builds")}
	for i, id := range []string{"c-newest", "a-second", "d-third", "b-oldest"} {
		bin := Binary(store.Release(id), "kaji-cli")
		if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, []byte("cli"), 0o700); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-time.Duration(i+2) * 24 * time.Hour)
		for _, path := range []string{bin, filepath.Dir(bin)} {
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := PruneVersions(context.Background(), home, "0.1.0.8", false); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadDir(filepath.Join(store.Root, "versions"))
	if err != nil || len(left) != 2 || left[0].Name() != "a-second" || left[1].Name() != "c-newest" {
		t.Fatalf("left %v, %v; want the newest two", left, err)
	}
}
