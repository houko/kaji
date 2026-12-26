//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/errgroup"
)

// keepBuilds is how many builds stay on disk.
const keepBuilds = 3

// Build is the CLI of one commit for the platforms of the nodes, or for all once it is complete (see Source.complete).
type Build struct {
	Commit   string                               `json:"commit"`
	Version  string                               `json:"version"`
	Binaries map[string]devrelease.PlatformBinary `json:"binaries"`
	// Index is the signed list of the binaries, by which daemons update themselves. Only the build of a signed release has one.
	Index string `json:"index,omitempty"`
}

// name identifies the build for a platform on a node.
func (b Build) name(platform string) string {
	return b.Version + "-" + b.Binaries[platform].SHA256[:12]
}

// Source is a branch of a git remote, and the directory where its commits are fetched and built. It never touches a checkout.
type Source struct {
	URL, Branch, Dir string
	// Release makes the builds releases, with the next version number. Without it they are development builds.
	Release bool
	// Key signs the releases, so that daemons update themselves to them. It may be nil.
	Key *backendrelease.SigningKey
	// Platforms returns which of protocol.RolloutPlatforms to build; nil means all. The platform of this computer is always built, to try it out.
	Platforms func(ctx context.Context) []string
	// Log tells how long the stages of a build took, and about a check that only passed when it was repeated. It may be nil, and is called from several goroutines.
	Log func(format string, args ...any)
}

// OriginOf returns the URL of the remote "origin" when repo is a checkout, and repo itself otherwise.
func OriginOf(ctx context.Context, repo string) (string, error) {
	if info, err := os.Stat(repo); err != nil || !info.IsDir() {
		return repo, nil
	}
	url, err := git(ctx, repo, "remote", "get-url", "origin")
	if err != nil {
		return "", fmt.Errorf("find the remote of %s: %w", repo, err)
	}
	return url, nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	// A stalled transfer or a question nobody can answer must not stop the watch.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_HTTP_LOW_SPEED_LIMIT=1000", "GIT_HTTP_LOW_SPEED_TIME=30")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=15")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// Head returns the newest commit of the branch without fetching it.
func (s Source) Head(ctx context.Context) (string, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return "", err
	}
	out, err := git(ctx, s.Dir, "ls-remote", "--exit-code", s.URL, "refs/heads/"+s.Branch)
	if err != nil {
		return "", err
	}
	commit, _, _ := strings.Cut(out, "\t")
	if len(commit) != 40 {
		return "", fmt.Errorf("the remote has no branch %s", s.Branch)
	}
	return commit, nil
}

// Repository returns the GitHub repository of the source as owner/name, or "" for one elsewhere.
func (s Source) Repository() string {
	r, err := repository.Parse(s.URL)
	if err != nil || r.Host != gitHubHost {
		return ""
	}
	return r.Owner + "/" + r.Name
}

func (s Source) repo() string { return filepath.Join(s.Dir, "source.git") }

// Fetch gets the branch and the release tags, which number the builds.
func (s Source) Fetch(ctx context.Context) error {
	if _, err := git(ctx, s.Dir, "init", "--quiet", "--bare", s.repo()); err != nil {
		return err
	}
	_, err := git(ctx, s.repo(), "fetch", "--quiet", "--force", "--no-tags", s.URL, "+refs/heads/"+s.Branch+":refs/heads/"+s.Branch, "+refs/tags/v*:refs/tags/v*")
	return err
}

func (s Source) buildDir(name string) string { return filepath.Join(s.Dir, "builds", name) }

// buildName names the directory of a build. The build of a release has other bytes than the development build of the same commit.
func (s Source) buildName(commit string) string {
	if s.Release {
		return commit + "-release"
	}
	return commit
}

// Load returns the finished build of commit, if it is still on disk.
func (s Source) Load(commit string) (Build, error) {
	var b Build
	data, err := os.ReadFile(filepath.Join(s.buildDir(s.buildName(commit)), "build.json"))
	if err != nil {
		return b, err
	}
	return b, json.Unmarshal(data, &b)
}

// usable reports whether a finished build can still be rolled out. Another commit may have been released under its version since.
func (s Source) usable(ctx context.Context, b Build) bool {
	if !s.Release {
		return true
	}
	tagged, err := git(ctx, s.repo(), "for-each-ref", "--format=%(objectname) %(*objectname)", "refs/tags/v"+b.Version)
	return err == nil && (tagged == "" || strings.Contains(tagged, b.Commit))
}

// newerRelease reports whether version is that of a release and above newest, which is empty when there is none.
func newerRelease(version, newest string) bool {
	return backendrelease.Version("v"+version) != "" && (newest == "" || backendrelease.Newer(version, newest))
}

// releaseVersion returns the version to release commit as, by the rules of the release workflow. That one counts from the tags at GitHub, which come after the nodes and leave versions out, so a number that a node was offered here is used up as well.
func (s Source) releaseVersion(ctx context.Context, commit string) (string, error) {
	out, err := script(ctx, s.repo(), commit, "next-version.sh", nil, commit)
	if err != nil {
		return "", err
	}
	if out == "" {
		return "", errors.New("a release has this commit already")
	}
	if backendrelease.Version("v"+out) == "" {
		return "", fmt.Errorf("%q is not the version of a release", out)
	}
	st, err := LoadState(s.Dir)
	if err != nil {
		return "", err
	}
	if st.Newest == "" || newerRelease(out, st.Newest) {
		return out, nil
	}
	dot := strings.LastIndexByte(st.Newest, '.')
	number, err := strconv.Atoi(st.Newest[dot+1:])
	if err != nil {
		return "", err
	}
	return st.Newest[:dot+1] + strconv.Itoa(number+1), nil
}

// script runs a script of the release workflow as it is in commit, in the bare repository repo, and returns its standard output.
func script(ctx context.Context, repo, commit, name string, env []string, args ...string) (string, error) {
	text, err := git(ctx, repo, "show", commit+":.github/scripts/"+name)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "bash", append([]string{"-c", text, name}, args...)...)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()+string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// Build builds a fetched commit for the platforms of the nodes and starts the build for this computer in an empty home, so that nothing reaches a node that does not compile or does not start. The commit of a release also has to pass Check, because its build goes to every user.
func (s Source) Build(ctx context.Context, commit string) (Build, error) {
	if b, err := s.Load(commit); err == nil && s.usable(ctx, b) {
		return b, nil
	}
	dir := s.buildDir(s.buildName(commit))
	if err := os.RemoveAll(dir); err != nil {
		return Build{}, err
	}
	b, err := s.build(ctx, commit, dir)
	if err == nil {
		err = devrelease.WriteJSON(filepath.Join(dir, "build.json"), b)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return Build{}, err
	}
	s.prune(s.buildName(commit))
	return b, nil
}

func (s Source) build(ctx context.Context, commit, dir string) (Build, error) {
	release := ""
	if s.Release {
		var err error
		if release, err = s.releaseVersion(ctx, commit); err != nil {
			return Build{}, err
		}
	}
	return s.buildAndCheck(ctx, commit, dir, release)
}

// complete returns b with the platforms no node has and, with a key, the signed index: what a release needs for everybody else. The nodes never wait for it. b itself and its files stay as they are, because the nodes may still be getting them.
func (s Source) complete(ctx context.Context, b Build) (Build, error) {
	missing := slices.DeleteFunc(slices.Clone(protocol.RolloutPlatforms), func(p string) bool { _, ok := b.Binaries[p]; return ok })
	if len(missing) == 0 && (s.Key == nil || b.Index != "") {
		return b, nil
	}
	dir := filepath.Join(s.buildDir(s.buildName(b.Commit)), "release")
	if err := os.RemoveAll(dir); err != nil {
		return b, err
	}
	// The next merge may be built beside this.
	_, built, err := devrelease.BuildPlatforms(ctx, s.repo(), b.Commit, dir, devrelease.PlatformBuild{Release: b.Version, Platforms: missing, Procs: max(1, runtime.GOMAXPROCS(0)/4), SignTool: s.Key != nil})
	if err != nil {
		return b, fmt.Errorf("build the rest of the release: %w", err)
	}
	full := b
	full.Binaries = maps.Clone(b.Binaries)
	maps.Copy(full.Binaries, built)
	if s.Key != nil {
		info, err := devrelease.ProbeBinary(ctx, full.Binaries[hostPlatform].Path)
		if err != nil {
			return b, err
		}
		full.Index = filepath.Join(dir, backendrelease.Index)
		if err := full.sign(ctx, devrelease.Binary(dir, devrelease.SignTool), *s.Key, info.ProtocolVersion); err != nil {
			return b, err
		}
	}
	return full, nil
}

// buildAndCheck builds for the nodes and, for a release, checks the commit at the same time. The first of them that fails ends the other.
func (s Source) buildAndCheck(ctx context.Context, commit, dir, release string) (b Build, err error) {
	started := time.Now()
	g, ctx := errgroup.WithContext(ctx)
	procs := runtime.GOMAXPROCS(0)
	if release != "" {
		procs = max(1, procs/2)
		g.Go(func() error {
			if err := s.Check(ctx, commit); err != nil {
				return fmt.Errorf("check the commit: %w", err)
			}
			s.log("%s passed the checks in %s", short(commit), time.Since(started).Round(time.Second))
			return nil
		})
	}
	g.Go(func() error {
		platforms := protocol.RolloutPlatforms
		if s.Platforms != nil {
			platforms = s.Platforms(ctx)
		}
		if slices.Contains(protocol.RolloutPlatforms, hostPlatform) && !slices.Contains(platforms, hostPlatform) {
			platforms = append(slices.Clone(platforms), hostPlatform)
		}
		version, binaries, err := devrelease.BuildPlatforms(ctx, s.repo(), commit, dir, devrelease.PlatformBuild{Release: release, Platforms: platforms, Procs: procs})
		if err != nil {
			return err
		}
		b = Build{Commit: commit, Version: version, Binaries: binaries}
		if bin, ok := binaries[hostPlatform]; ok {
			info, err := devrelease.ProbeBinary(ctx, bin.Path)
			if err == nil && info.Version != version {
				err = fmt.Errorf("it is version %s, not %s", info.Version, version)
			}
			if err != nil {
				return fmt.Errorf("try out the build: %w", err)
			}
		}
		s.log("%s was built for %s in %s", version, strings.Join(platforms, ", "), time.Since(started).Round(time.Second))
		return nil
	})
	err = g.Wait()
	return b, err
}

// sign writes the index of the build. The index names the binaries as the files of the release and expects them beside it, so it links them there.
func (b Build) sign(ctx context.Context, tool string, key backendrelease.SigningKey, protocolVersion int) error {
	paths := map[string]string{}
	for platform, bin := range b.Binaries {
		path := filepath.Join(filepath.Dir(b.Index), fileName(platform))
		if err := os.Link(bin.Path, path); err != nil {
			return err
		}
		bin.Path = path
		b.Binaries[platform], paths[platform] = bin, path
	}
	return backendrelease.Sign(ctx, tool, key, b.Version, protocolVersion, paths, b.Index)
}

// prune removes all but the newest builds. What is on the nodes does not depend on them.
func (s Source) prune(keep string) {
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "builds"))
	type old struct {
		dir string
		at  time.Time
	}
	var olds []old
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.IsDir() && e.Name() != keep {
			olds = append(olds, old{s.buildDir(e.Name()), info.ModTime()})
		}
	}
	slices.SortFunc(olds, func(a, b old) int { return b.at.Compare(a.at) })
	for i, o := range olds {
		if i >= keepBuilds-1 {
			_ = os.RemoveAll(o.dir)
		}
	}
}

// copyFile copies the program src to dst by way of a temporary file in tmpDir on the same disk.
func copyFile(dst, src, tmpDir string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(tmpDir, ".receiving-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, in)
	if err = errors.Join(err, tmp.Chmod(0o700), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
