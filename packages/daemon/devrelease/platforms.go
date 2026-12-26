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
)

// PlatformBinary is the kaji CLI built for one platform.
type PlatformBinary struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// SignTool is the name of the NSGo command that BuildPlatforms puts beside the builds of a release, to sign them.
const SignTool = "nsgo"

// BuildPlatforms builds the kaji CLI of commit rev for each platform ("os/arch") below out, from a snapshot of the commit. repo may be bare. A development build gets the version that localVersion counts; with release, the version of a release, it is built as backend-release.yml does it and comes with SignTool. It returns the version they share, or fails without a usable set when one platform does not build.
func BuildPlatforms(ctx context.Context, repo, rev, out, release string, platforms []string) (version string, built map[string]PlatformBinary, err error) {
	if version = release; version == "" {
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
	if release != "" {
		ld += " -X github.com/yldm-ai/kaji/packages/daemon/server.Channel=release"
		if _, err := runIn(ctx, src, env, "go", "build", "-buildvcs=false", "-trimpath", "-o", Binary(out, SignTool), "github.com/nsgo-dev/nsgo/cmd/nsgo"); err != nil {
			return "", nil, fmt.Errorf("build the signing tool: %w", err)
		}
	} else {
		ld += " -X main.developmentRevision=" + rev
	}
	built = make(map[string]PlatformBinary, len(platforms))
	for _, platform := range platforms {
		goos, arch, ok := strings.Cut(platform, "/")
		if !ok {
			return "", nil, fmt.Errorf("%q is not a platform such as linux/amd64", platform)
		}
		path := filepath.Join(out, goos+"-"+arch, "kaji-cli")
		if goos == "windows" {
			path += ".exe"
		}
		if _, err := runIn(ctx, src, append(env[:len(env):len(env)], "GOOS="+goos, "GOARCH="+arch), "go", "build", "-buildvcs=false", "-trimpath", "-ldflags", ld, "-o", path, "./apps/cli"); err != nil {
			return "", nil, fmt.Errorf("build for %s: %w", platform, err)
		}
		if goos == "darwin" {
			if err := signAdHoc(ctx, path); err != nil {
				return "", nil, err
			}
		}
		info, err := os.Stat(path)
		if err != nil {
			return "", nil, err
		}
		sum, err := Digest(path)
		if err != nil {
			return "", nil, err
		}
		built[platform] = PlatformBinary{Path: path, SHA256: sum, Size: info.Size()}
	}
	return version, built, nil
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
