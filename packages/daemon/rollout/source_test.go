//go:build !js && !ios && !android

package rollout

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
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
	version, built, err := devrelease.BuildPlatforms(ctx, s.repo(), head, t.TempDir(), "", Platforms)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(version, "0.2.0.") || !strings.Contains(version, "-dev.") || len(built) != len(Platforms) {
		t.Fatalf("version %q, built %v", version, built)
	}
	for platform, bin := range built {
		if sum, err := devrelease.Digest(bin.Path); err != nil || sum != bin.SHA256 || bin.Size == 0 {
			t.Errorf("%s: %+v, %v", platform, bin, err)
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
	// With a key, a build that is not published yet has to be signed.
	signed := s
	signed.Key = &backendrelease.SigningKey{}
	if signed.usable(t.Context(), b) {
		t.Fatal("an unsigned build would be released although there is a key")
	}
	// The release workflow took the number for an earlier commit, so the build is of no use any more.
	run("tag", "v0.2.0.101", "HEAD~1")
	fetch()
	if version, err := s.releaseVersion(t.Context(), head); err != nil || version != "0.2.0.102" || s.usable(t.Context(), b) {
		t.Fatalf("version %q, %v", version, err)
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
