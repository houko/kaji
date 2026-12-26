//go:build unix && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// testKey returns a new secret key and the signing key made of it.
func testKey(t *testing.T) (string, backendrelease.SigningKey) {
	t.Helper()
	secret, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	key, err := backendrelease.ParseSigningKey(secret.String(), secret.Public().String())
	if err != nil {
		t.Fatal(err)
	}
	return secret.String(), key
}

func TestReleaseTargetNeedsTheKeyOfInstalledDaemons(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_TOKEN", "gh-token")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	other, _ := testKey(t)
	for key, want := range map[string]string{"": "set NSGO_UPDATES_KEY", other: "installed daemons trust", "hunter2": "NSGO_UPDATES_KEY"} {
		t.Setenv(backendrelease.KeyVariable, key)
		_, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "release"}, "git@github.com:yldm-ai/kaji.git")
		if err == nil || !strings.Contains(err.Error(), want) || key != "" && strings.Contains(err.Error(), key) {
			t.Errorf("error %v, want %q", err, want)
		}
		if key != "" && os.Getenv(backendrelease.KeyVariable) != "" {
			t.Error("the builds inherit the key")
		}
	}
}

// `github` publishes releases of Kaji, and nothing but Kaji's own repository gets them.
func TestGitHubTargetPublishesReleasesOfKaji(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_TOKEN", "gh-token")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv(backendrelease.KeyVariable, "")
	const kaji = "git@github.com:yldm-ai/kaji.git"
	for _, c := range []struct {
		source, repo string
		release      bool
	}{
		{kaji, "", true},
		{kaji, "YLDM-ai/kaji", true},
		{kaji, "me/builds", false},
		{"https://github.com/me/kaji", "", false},
		{"https://github.com/me/kaji", "yldm-ai/kaji", false},
	} {
		target, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "github", GitHub: protocol.RolloutGitHubConfig{Repo: c.repo}}, c.source)
		if err != nil {
			t.Fatal(err)
		}
		release, ok := target.(*Release)
		if ok != c.release {
			t.Errorf("%+v: got %T", c, target)
		}
		if !ok {
			continue
		}
		var source Source
		if release.Bind(&source); release.Signed() || !source.Release || source.Key != nil {
			t.Errorf("%+v: signed without a key, source %+v", c, source)
		}
	}
	// A wrong key is a mistake and not a wish for an unsigned release.
	other, _ := testKey(t)
	t.Setenv(backendrelease.KeyVariable, other)
	if _, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "github"}, kaji); err == nil || !strings.Contains(err.Error(), "installed daemons trust") {
		t.Fatalf("error %v", err)
	}
}

// releaseTarget returns a Release for s whose latest release holds the desktop files, with a stand-in for gh that lists them.
func releaseTarget(t *testing.T, s *releases) (*Release, string) {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	base := srv.URL + "/"
	client, err := github.NewClient(github.WithAuthToken("gh-token"), github.WithURLs(&base, &base))
	if err != nil {
		t.Fatal(err)
	}
	origin, run := newOrigin(t)
	carry, err := os.ReadFile("../../../.github/scripts/carry-desktop.sh")
	if err != nil {
		t.Fatal(err)
	}
	scripts, bin := filepath.Join(origin, ".github", "scripts"), t.TempDir()
	gh := `#!/bin/sh
[ "$GITHUB_REPOSITORY" = o/r ] || exit 1
cd "$(dirname "$0")" && echo desktop > desktop
for f in kaji-0.2.0.7-macos-arm64.dmg appcast-macos_arm64.xml install.sh kaji-0.2.0.8-windows-x64-setup.exe appcast-windows_x64.xml install.ps1 kaji-cli-windows-amd64.exe nsgo-update.yaml; do echo "$f file://$PWD/desktop e1eb72e080d8498fb7988921455ab4e66cc25cefd4b1a802446ed9e798e18b8b"; done
`
	if err := errors.Join(os.MkdirAll(scripts, 0o755), os.WriteFile(filepath.Join(scripts, "carry-desktop.sh"), carry, 0o644), os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o700)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	run("add", ".")
	run("commit", "--quiet", "-m", "three")
	source := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	head, err := source.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	target := &Release{gitHub: &gitHub{client: client, owner: "o", repo: "r", tagCommit: true}}
	_, key := testKey(t)
	target.key = &key
	target.Bind(&source)
	if source.Key == nil || !source.Release {
		t.Fatal("the source builds no releases")
	}
	return target, head
}

func releaseBuild(t *testing.T, commit, version string) Build {
	t.Helper()
	b := testBuild(t, commit)
	b.Version = version
	delete(b.Binaries, "windows/amd64")
	b.Index = filepath.Join(t.TempDir(), backendrelease.Index)
	if err := os.WriteFile(b.Index, []byte("signed"), 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRelease(t *testing.T) {
	s := &releases{files: map[int64][]byte{}, next: 100, latest: "v0.2.0.170", tags: []string{"v0.2.0.170"}, list: []*github.RepositoryRelease{
		{ID: 1, TagName: "v0.2.0.170"},
		{ID: 2, TagName: "v0.2.0.171", Draft: true, Body: new("written by hand")},
	}}
	target, head := releaseTarget(t, s)
	b := releaseBuild(t, head, "0.2.0.171")

	// An upload that breaks off is visible to nobody. The next one starts over and leaves alone what is not its own.
	s.failOn = backendrelease.Index
	if err := target.Upload(t.Context(), b); err == nil || !strings.Contains(err.Error(), s.failOn) {
		t.Fatalf("error %v", err)
	}
	s.failOn = ""
	for range 2 {
		if err := errors.Join(target.Upload(t.Context(), b), target.Prune(t.Context(), b)); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := s.names(), []string{"v0.2.0.170", "v0.2.0.171", "v0.2.0.171"}; !slices.Equal(got, want) {
		t.Fatalf("releases %v, want %v", got, want)
	}
	if want := "draft=true prerelease=true latest=false " + head; s.seen[len(s.seen)-1] != want {
		t.Fatalf("created %q, want %q", s.seen, want)
	}
	rel := s.list[2]
	var names []string
	for _, a := range rel.Assets {
		names = append(names, a.GetName())
	}
	slices.Sort(names)
	want := []string{"appcast-macos_arm64.xml", "appcast-windows_x64.xml", "install.ps1", "install.sh", "kaji-0.2.0.7-macos-arm64.dmg", "kaji-0.2.0.8-windows-x64-setup.exe", "kaji-backend.yaml", "kaji-cli-darwin-amd64", "kaji-cli-darwin-arm64", "kaji-cli-linux-amd64", "kaji-cli-linux-arm64", "kaji-cli-windows-amd64.exe", "nsgo-update.yaml"}
	if !slices.Equal(names, want) {
		t.Fatalf("files %v, want %v", names, want)
	}
	if !strings.Contains(rel.GetBody(), "macOS 0.2.0.7, Windows 0.2.0.8") {
		t.Fatalf("notes %q", rel.GetBody())
	}
	if out, err := download(t, target, b); err != nil || !strings.HasSuffix(out, "linux/amd64 apply\n") {
		t.Fatalf("%q, %v", out, err)
	}

	// Only the promotion shows it to updaters.
	if !rel.Prerelease || s.latest != "v0.2.0.170" {
		t.Fatalf("%+v is out before the nodes ran it, latest %s", rel, s.latest)
	}
	if err := target.Promote(t.Context(), b); err != nil || rel.Prerelease || s.latest != "v0.2.0.171" {
		t.Fatalf("%v, %+v, latest %s", err, rel, s.latest)
	}

	// A newer release stays the latest one.
	s.list = append(s.list, &github.RepositoryRelease{ID: 3, TagName: "v0.2.0.180"})
	s.latest = "v0.2.0.180"
	if err := target.Promote(t.Context(), b); err != nil || s.latest != "v0.2.0.180" {
		t.Fatalf("%v, latest %s", err, s.latest)
	}

	// The release workflow tags first and uploads later.
	s.tags = append(s.tags, "v0.2.0.181")
	taken := releaseBuild(t, head, "0.2.0.181")
	if err := target.Upload(t.Context(), taken); err == nil || !strings.Contains(err.Error(), "tagged elsewhere") {
		t.Fatalf("error %v", err)
	}
	if err := target.Promote(t.Context(), taken); err == nil {
		t.Fatal("promoted a release that is not there")
	}
}

func TestUnsignedReleaseBecomesTheLatest(t *testing.T) {
	s := &releases{files: map[int64][]byte{}, next: 100, latest: "v0.2.0.170", list: []*github.RepositoryRelease{{ID: 1, TagName: "v0.2.0.170"}}}
	target, head := releaseTarget(t, s)
	target.key = nil
	b := releaseBuild(t, head, "0.2.0.171")
	b.Index = ""
	if err := errors.Join(target.Upload(t.Context(), b), target.Promote(t.Context(), b)); err != nil {
		t.Fatal(err)
	}
	rel := s.list[1]
	if rel.TagName != "v0.2.0.171" || rel.Draft || rel.Prerelease || s.latest != rel.TagName {
		t.Fatalf("%+v, latest %s", rel, s.latest)
	}
	if !strings.Contains(rel.GetBody(), "not signed for automatic updates") {
		t.Fatalf("notes %q", rel.GetBody())
	}
	if len(rel.Assets) != len(releasePlatforms)+8 || slices.ContainsFunc(rel.Assets, func(a *github.ReleaseAsset) bool { return a.GetName() == backendrelease.Index }) {
		t.Fatalf("files %v", rel.Assets)
	}
}

// TestSignedIndexIsAccepted signs with the NSGo command that a release build uses.
func TestSignedIndexIsAccepted(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "nsgo")
	if out, err := exec.Command("go", "build", "-o", tool, "github.com/nsgo-dev/nsgo/cmd/nsgo").CombinedOutput(); err != nil {
		t.Skipf("the NSGo command does not build here: %v\n%s", err, out)
	}
	_, key := testKey(t)
	b := releaseBuild(t, commit(0), "0.2.0.171")
	b.Index = filepath.Join(t.TempDir(), backendrelease.Index)
	// BuildPlatforms gives the binaries the same name in different folders.
	for platform, bin := range b.Binaries {
		path := filepath.Join(filepath.Dir(b.Index), strings.ReplaceAll(platform, "/", "-"), "kaji-cli")
		if err := errors.Join(os.Mkdir(filepath.Dir(path), 0o700), os.Rename(bin.Path, path)); err != nil {
			t.Fatal(err)
		}
		bin.Path = path
		b.Binaries[platform] = bin
	}
	if err := b.sign(t.Context(), tool, key, protocol.ProtocolVersion); err != nil {
		t.Fatal(err)
	}
	index, err := os.ReadFile(b.Index)
	if err != nil {
		t.Fatal(err)
	}
	for platform, bin := range b.Binaries {
		if name := fileName(platform); filepath.Base(bin.Path) != name || !strings.Contains(string(index), name) {
			t.Errorf("%s is at %s, and the index says\n%s", platform, bin.Path, index)
		}
	}
}

// promoter is a target that counts promotions, and fails the first times.
type promoter struct {
	fakeTarget
	failures, calls int
}

func (p *promoter) Promote(context.Context, Build) error {
	p.calls++
	if p.calls <= p.failures {
		return errors.New("offline")
	}
	return nil
}

func TestOnlyABuildThatWorksIsReleased(t *testing.T) {
	works := func(o Outcome) Result { return Result{Outcome: o, Version: "v-c1"} }
	for name, c := range map[string]struct {
		nodes    [][]Result
		failures int
		want     int
		released bool
	}{
		"rolled out":                {[][]Result{{works(Rolled), works(Current)}}, 0, 1, true},
		"one host is off":           {[][]Result{{works(Rolled), works(Current)}, {{Outcome: Waiting}}, {{Outcome: Skipped}}}, 0, 1, true},
		"GitHub is out of reach":    {[][]Result{{works(Rolled), works(Current)}}, 2, 3, true},
		"a later host fails":        {[][]Result{{works(Rolled), works(Current)}, {{Outcome: Failed, Detail: "crashed"}}}, 0, 0, false},
		"nobody took it":            {[][]Result{{{Outcome: Skipped}}, {{Outcome: Waiting}}}, 0, 0, false},
		"the hosts run a newer one": {[][]Result{{{Outcome: Current, Version: "v-c2"}}}, 0, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fixture{head: "c0"}
				for i, results := range c.nodes {
					f.nodes = append(f.nodes, &fakeNode{id: fmt.Sprint(i), results: results})
				}
				dir, target := t.TempDir(), &promoter{failures: c.failures}
				r := f.runner(t, dir)
				r.Target = target
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- r.Watch(ctx) }()
				pause(time.Second)
				f.head = "c1"
				pause(time.Hour)
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				ro := state(t, dir).Rollout
				if target.calls != c.want || (ro.Released != nil) != c.released {
					t.Fatalf("%d promotions, want %d; rollout %+v", target.calls, c.want, ro)
				}
				// Nothing is uploaded that did not work on the nodes.
				if target.uploads != c.want {
					t.Fatalf("%d uploads, want %d", target.uploads, c.want)
				}
			})
		})
	}
}

func TestAReleaseGoesOnUpdatingItself(t *testing.T) {
	got := map[string]string{}
	for _, version := range []string{"0.2.0.171", "0.2.0.171-dev.3"} {
		got[version] = repoOf(version)
	}
	if want := map[string]string{"0.2.0.171": backendrelease.Repository, "0.2.0.171-dev.3": Repo}; !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
