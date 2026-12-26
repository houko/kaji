//go:build !js && !ios && !android

package rollout

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newOrigin creates a repository shaped like Kaji's, whose desktop app needs a module nobody can get.
func newOrigin(t *testing.T) (dir string, run func(args ...string) string) {
	t.Helper()
	dir = t.TempDir()
	run = func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for name, content := range map[string]string{
		"go.work":              "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n)\n",
		"apps/cli/go.mod":      "module github.com/yldm-ai/kaji/apps/cli\n\ngo 1.27\n",
		"apps/cli/main.go":     "package main\n\nvar developmentRevision string\n\nfunc main() { println(developmentRevision) }\n",
		"apps/kaji/go.mod":     "module github.com/yldm-ai/kaji/apps/kaji\n\ngo 1.27\n\nrequire example.invalid/private v1.0.0\n",
		"apps/kaji/nsgo.yaml":  "name: Kaji\nversion: 0.2.0.0\n",
		"apps/kaji/private.go": "package kaji\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "--quiet", "--initial-branch=main")
	run("add", ".")
	run("commit", "--quiet", "-m", "one")
	run("tag", "v0.2.0.100")
	run("commit", "--quiet", "--allow-empty", "-m", "two")
	return dir, run
}

func TestSourceFollowsAndBuildsABranch(t *testing.T) {
	origin, run := newOrigin(t)
	ctx := t.Context()
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	head, err := s.Head(ctx)
	if err != nil || head != run("rev-parse", "HEAD") {
		t.Fatalf("head %q, %v", head, err)
	}
	if err := s.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	version, built, err := devrelease.BuildPlatforms(ctx, s.repo(), head, t.TempDir(), devrelease.PlatformBuild{Platforms: protocol.RolloutPlatforms, Procs: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(version, "0.2.0.") || !strings.Contains(version, "-dev.") || len(built) != len(protocol.RolloutPlatforms) {
		t.Fatalf("version %q, built %v", version, built)
	}
	for platform, bin := range built {
		if sum, err := devrelease.Digest(bin.Path); err != nil || sum != bin.SHA256 || bin.Size == 0 {
			t.Errorf("%s: %+v, %v", platform, bin, err)
		}
		// The hash above is that of the signed file.
		if runtime.GOOS == "darwin" && strings.HasPrefix(platform, "darwin/") {
			if out, err := exec.Command("/usr/bin/codesign", "--verify", "--strict", bin.Path).CombinedOutput(); err != nil {
				t.Errorf("%s has no valid signature: %v: %s", platform, err, out)
			}
		}
	}
	if out, err := exec.Command(built[hostPlatform].Path).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != head {
		t.Errorf("the build for this computer says %q, %v", out, err)
	}

	// It compiles, but it is no daemon, so it reaches no node.
	if _, err := s.Build(ctx, head); err == nil || !strings.Contains(err.Error(), "try out the build") {
		t.Fatalf("a build that does not start: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(s.Dir, "builds")); len(left) != 0 {
		t.Fatalf("the bad build is still there: %v", left)
	}

	// A branch that was set back is followed too.
	run("reset", "--quiet", "--hard", "HEAD~1")
	if back, err := s.Head(ctx); err != nil || back == head {
		t.Fatalf("head %q, %v", back, err)
	}
	if err := s.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := (Source{URL: origin, Branch: "nope", Dir: s.Dir}).Head(ctx); err == nil {
		t.Fatal("found a branch that does not exist")
	}
}

func TestCheckRunsTheTestsOfACommit(t *testing.T) {
	origin, run := newOrigin(t)
	t.Setenv("KAJI_HOME", "/the/real/home")
	commit := func(name, content string) string {
		t.Helper()
		path := filepath.Join(origin, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
		run("add", ".")
		run("commit", "--quiet", "-m", name)
		return run("rev-parse", "HEAD")
	}
	commit("go.work", "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n")
	commit("packages/daemon/go.mod", "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n")
	good := commit("packages/daemon/daemon_test.go", `package daemon

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestAlone(t *testing.T) {
	if home, _ := os.UserHomeDir(); !strings.Contains(home, ".check-") || os.Getenv("KAJI_HOME") != "" {
		t.Fatalf("home %s, KAJI_HOME=%s", home, os.Getenv("KAJI_HOME"))
	}
	if out, err := exec.Command("git", "commit", "--quiet", "--allow-empty", "-m", "a test may commit").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
`)
	broken := commit("apps/cli/main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestBroken(t *testing.T) { t.Fatal(\"it is broken\") }\n")
	// It fails the first time only: the marker is outside of the clone.
	marker := filepath.Join(t.TempDir(), "ran")
	moody := commit("apps/cli/main_test.go", fmt.Sprintf("package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMoody(t *testing.T) {\n\tfmt.Println(\"some output\")\n\tif os.Mkdir(%q, 0o700) == nil {\n\t\tt.Fatal(\"it is moody\")\n\t}\n}\n", marker))
	suspicious := commit("apps/cli/main_test.go", "package main\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n)\n\nfunc TestVet(t *testing.T) { fmt.Printf(\"%d\", \"text\") }\n")

	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), good); err != nil {
		t.Errorf("a good commit: %v", err)
	}
	if err := s.Check(t.Context(), broken); err == nil || !strings.Contains(err.Error(), "it is broken") || strings.Contains(err.Error(), "ok  \t") {
		t.Errorf("a failing test: %v", err)
	}
	// The desktop app is not tested here, and no test can depend on it unnoticed.
	run("checkout", "--quiet", "-B", "main", good)
	desktop := commit("apps/kaji/private.go", "package kaji\n\n// changed\n")
	reads := commit("apps/cli/main_test.go", "package main\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestReads(t *testing.T) {\n\tif _, err := os.Stat(\"../kaji/nsgo.yaml\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif _, err := os.Stat(\"../kaji/private.go\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n")
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	var logged string
	s.Log = func(format string, args ...any) { logged += fmt.Sprintf(format, args...) }
	if err := s.Check(t.Context(), desktop); err != nil || !strings.Contains(logged, "changes nothing") {
		t.Errorf("a commit that changes the desktop app only: %v, logged %q", err, logged)
	}
	logged = ""
	if err := s.Check(t.Context(), reads); err == nil || !strings.Contains(err.Error(), "private.go") || strings.Contains(logged, "changes nothing") {
		t.Errorf("a test that reads the desktop app: %v, logged %q", err, logged)
	}
	if err := s.Check(t.Context(), moody); err != nil || !strings.Contains(logged, "apps/cli failed once") || !strings.Contains(logged, ": --- FAIL: TestMoody") || !strings.Contains(logged, "it is moody") {
		t.Errorf("a test that fails once: %v, logged %q", err, logged)
	}
	if err := s.Check(t.Context(), suspicious); err == nil || !strings.Contains(err.Error(), "of wrong type") {
		t.Errorf("a finding of vet: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.Dir, ".check-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestDividedTestsAllRunOnce(t *testing.T) {
	for _, count := range []int{0, 1, 2, 7, 424} {
		var tests []string
		for i := range count {
			tests = append(tests, fmt.Sprintf("Test%d", i))
		}
		// One that the list did not have, such as a test whose name the caller failed to read, runs too.
		tests = append(tests, "TestUnlisted")
		runs := map[string]int{}
		flags := divide(tests[:count], 8)
		if len(flags) != max(1, min(count, 8)) {
			t.Fatalf("%d tests: %d parts", count, len(flags))
		}
		for _, flag := range flags {
			pattern, skip := strings.CutPrefix(flag, "-test.skip=")
			re := regexp.MustCompile(strings.TrimPrefix(pattern, "-test.run="))
			for _, name := range tests {
				if re.MatchString(name) != skip {
					runs[name]++
				}
			}
		}
		for _, name := range tests {
			if runs[name] != 1 {
				t.Errorf("%d tests: %s runs %d times", count, name, runs[name])
			}
		}
	}
	if got := testNames("TestA\nBenchmarkB\nExampleC\nFuzzD\n"); !slices.Equal(got, []string{"TestA", "ExampleC", "FuzzD"}) {
		t.Errorf("names %v", got)
	}
}

// TestTimeOfARelease builds and checks a commit of the repository KAJI_ROLLOUT_TIMING as `kaji rollout` does for a release, without signing it or giving it to a host, and logs how long the stages took. KAJI_ROLLOUT_TIMING_COMMIT is the commit, or else the newest one of main.
func TestTimeOfARelease(t *testing.T) {
	repo := os.Getenv("KAJI_ROLLOUT_TIMING")
	if repo == "" {
		t.Skip("KAJI_ROLLOUT_TIMING is not set")
	}
	s := Source{URL: repo, Branch: "main", Dir: t.TempDir(), Release: true, Log: t.Logf}
	commit, err := s.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c := os.Getenv("KAJI_ROLLOUT_TIMING_COMMIT"); c != "" {
		commit = c
	}
	if _, err := s.buildAndCheck(t.Context(), commit, t.TempDir(), "0.0.0.1"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := s.Check(t.Context(), commit); err != nil {
		t.Fatal(err)
	}
	t.Logf("checking the same files again took %s", time.Since(started).Round(time.Millisecond))
}

func TestReleaseBuildsAreNumberedLikeTheWorkflow(t *testing.T) {
	origin, run := newOrigin(t)
	next, err := os.ReadFile("../../../.github/scripts/next-version.sh")
	if err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(origin, ".github", "scripts")
	if err := errors.Join(os.MkdirAll(scripts, 0o755), os.WriteFile(filepath.Join(scripts, "next-version.sh"), next, 0o644)); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "--quiet", "-m", "three")
	head := run("rev-parse", "HEAD")
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), Release: true}
	fetch := func() {
		t.Helper()
		if _, err := s.Head(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := s.Fetch(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	fetch()
	b := Build{Commit: head, Version: "0.2.0.101"}
	if version, err := s.releaseVersion(t.Context(), head); err != nil || version != b.Version || !s.usable(t.Context(), b) {
		t.Fatalf("version %q, %v", version, err)
	}
	// The release workflow took the number for an earlier commit, so the build is of no use any more.
	run("tag", "v0.2.0.101", "HEAD~1")
	fetch()
	if version, err := s.releaseVersion(t.Context(), head); err != nil || version != "0.2.0.102" || s.usable(t.Context(), b) {
		t.Fatalf("version %q, %v", version, err)
	}
	// Numbers that went to the nodes count although GitHub does not know them yet.
	for newest, want := range map[string]string{"0.2.0.101": "0.2.0.102", "0.2.0.102": "0.2.0.103", "0.2.0.109": "0.2.0.110", "0.3.0.100": "0.3.0.101"} {
		if err := devrelease.WriteJSON(statePath(s.Dir), State{Newest: newest}); err != nil {
			t.Fatal(err)
		}
		if version, err := s.releaseVersion(t.Context(), head); err != nil || version != want {
			t.Fatalf("after %s: version %q, %v", newest, version, err)
		}
	}
	if err := os.Remove(statePath(s.Dir)); err != nil {
		t.Fatal(err)
	}
	// Its own release has the tag too.
	run("tag", "-a", "-m", "release", "v0.2.0.102")
	fetch()
	b.Version = "0.2.0.102"
	if version, err := s.releaseVersion(t.Context(), head); err == nil || !strings.Contains(err.Error(), "already") || !s.usable(t.Context(), b) {
		t.Fatalf("version %q, %v", version, err)
	}
}

func TestOriginOfACheckout(t *testing.T) {
	dir, run := newOrigin(t)
	if _, err := OriginOf(t.Context(), dir); err == nil {
		t.Fatal("a checkout without a remote was accepted")
	}
	run("remote", "add", "origin", "https://example.com/kaji.git")
	for _, repo := range []string{dir, "https://example.com/kaji.git"} {
		if url, err := OriginOf(t.Context(), repo); err != nil || url != "https://example.com/kaji.git" {
			t.Errorf("%s: %q, %v", repo, url, err)
		}
	}
}

func TestPruneKeepsTheNewestBuilds(t *testing.T) {
	s := Source{Dir: t.TempDir()}
	for i, name := range []string{"e", "d", "c", "b", "a"} {
		if err := os.MkdirAll(s.buildDir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(s.buildDir(name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	s.prune("e")
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "builds"))
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if strings.Join(left, " ") != "a b e" {
		t.Fatalf("left %v", left)
	}
}
