//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/shirou/gopsutil/v4/mem"
	"golang.org/x/sync/errgroup"
)

// PlatformBinary is the kaji CLI built for one platform.
type PlatformBinary struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// SignTool is the name of the NSGo command that signs a release.
const SignTool = "nsgo"

// PlatformBuild says what BuildPlatforms builds.
type PlatformBuild struct {
	// Release is the version of a release; empty means a development build.
	Release string
	// Platforms are pairs of "os/arch".
	Platforms []string
	// Procs is about how many processors to use, for as many platforms at the same time as the free memory allows.
	Procs int
	// SignTool also builds the command SignTool, from the same commit.
	SignTool bool
}

// BuildPlatforms builds the kaji CLI of commit rev for each platform below out, from a snapshot of the commit. repo may be bare. A development build gets the version that localVersion counts; a release is built as backend-release.yml does it. It returns the version they share, or fails without a usable set when one platform does not build.
func BuildPlatforms(ctx context.Context, repo, rev, out string, o PlatformBuild) (version string, built map[string]PlatformBinary, err error) {
	if version = o.Release; version == "" {
		version = localVersion(ctx, repo, rev)
	}
	if version == "" {
		return "", nil, fmt.Errorf("cannot tell the version of commit %s", rev)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return "", nil, err
	}
	src, err := os.MkdirTemp(out, ".source-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(src)
	if err := extractGitArchive(ctx, repo, rev, src); err != nil {
		return "", nil, err
	}
	if data, err := os.ReadFile(filepath.Join(src, "apps", "cli", "go.mod")); err != nil || !strings.HasPrefix(string(data), "module github.com/yldm-ai/kaji/apps/cli\n") {
		return "", nil, errors.New("expected a Kaji repository")
	}
	// Go sees the physical directory, also when out is behind a symlink.
	if src, err = filepath.EvalSymlinks(src); err != nil {
		return "", nil, err
	}
	env := append(os.Environ(), "GOWORK="+filepath.Join(src, "go.work"), "CGO_ENABLED=0")
	// The daemon must not need the private dependencies of the desktop app.
	if _, err := runIn(ctx, src, env, "go", "work", "edit", "-dropuse=./apps/kaji"); err != nil {
		return "", nil, err
	}
	ld := "-s -w -X github.com/yldm-ai/kaji/packages/daemon/server.Version=" + version + " -X github.com/yldm-ai/kaji/packages/daemon/server.Commit=" + rev
	lanes := max(1, min(Lanes(ctx, o.Procs/2, linkMemory), len(o.Platforms)))
	limit := fmt.Sprintf("-p=%d", max(1, o.Procs/lanes))
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(lanes)
	if o.Release != "" {
		ld += " -X github.com/yldm-ai/kaji/packages/daemon/server.Channel=release"
	} else {
		ld += " -X main.developmentRevision=" + rev
	}
	if o.SignTool {
		g.Go(func() error {
			if _, err := runIn(ctx, src, env, "go", "build", limit, "-buildvcs=false", "-trimpath", "-o", Binary(out, SignTool), "github.com/nsgo-dev/nsgo/cmd/nsgo"); err != nil {
				return fmt.Errorf("build the signing tool: %w", err)
			}
			return nil
		})
	}
	built = make(map[string]PlatformBinary, len(o.Platforms))
	var mu sync.Mutex
	for _, platform := range o.Platforms {
		g.Go(func() error {
			goos, arch, ok := strings.Cut(platform, "/")
			if !ok {
				return fmt.Errorf("%q is not a platform such as linux/amd64", platform)
			}
			path := filepath.Join(out, goos+"-"+arch, "kaji-cli")
			if goos == "windows" {
				path += ".exe"
			}
			if _, err := runIn(ctx, src, append(env[:len(env):len(env)], "GOOS="+goos, "GOARCH="+arch), "go", "build", limit, "-buildvcs=false", "-trimpath", "-ldflags", ld, "-o", path, "./apps/cli"); err != nil {
				return fmt.Errorf("build for %s: %w", platform, err)
			}
			if goos == "darwin" {
				if err := signAdHoc(ctx, path); err != nil {
					return err
				}
			}
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			sum, err := Digest(path)
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			built[platform] = PlatformBinary{Path: path, SHA256: sum, Size: info.Size()}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return "", nil, err
	}
	return version, built, nil
}

// linkMemory is what linking the CLI takes at its peak (2.4 GB in December 2026), with some room.
const linkMemory = 5 << 29

// Lanes returns how many commands that take about memory bytes each may run at the same time on procs processors. They get no more than half of the free memory, because a rollout builds and tests at the same time and is rarely alone on its computer.
func Lanes(ctx context.Context, procs int, memory uint64) int {
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		procs = min(procs, int(vm.Available/2/memory))
	}
	return max(1, procs)
}

// signAdHoc gives a Mac program a signature without an identity. Go signs only arm64 builds, and a Mac can kill an unsigned program (exit code 137). It has to happen before the hash is taken, by which hosts and daemons recognize the build. Only a Mac has codesign, so builds from Linux stay as Go made them.
func signAdHoc(ctx context.Context, path string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	if _, err := runIn(ctx, filepath.Dir(path), os.Environ(), "/usr/bin/codesign", "--force", "--sign", "-", path); err != nil {
		return fmt.Errorf("sign %s: %w", path, err)
	}
	return nil
}
