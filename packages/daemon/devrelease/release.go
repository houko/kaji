//go:build !js && !ios && !android

// Package devrelease builds and verifies immutable local Kaji releases for the desktop and CLI.
package devrelease

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

type Store struct {
	Root    string
	Desktop bool
}

const (
	ComponentFull   = "full"
	ComponentServer = "server"
)

type Manifest struct {
	Component                                        string `json:"Component,omitempty"`
	Revision, Source, Platform, App, Server, Channel string
	Protocol                                         int
	// MinProtocol is the oldest wire protocol version the release speaks; releases without it speak only Protocol.
	MinProtocol    int `json:"MinProtocol,omitempty"`
	StudioRevision int `json:"StudioRevision,omitempty"`
	// Version is the build's version; empty in packages that carry only their revision.
	Version string `json:"Version,omitempty"`
}

var (
	digestBufPool = sync.Pool{
		New: func() any {
			buf := make([]byte, 128<<10)
			return &buf
		},
	}
	sha256Pool = sync.Pool{
		New: func() any {
			return sha256.New()
		},
	}
)

func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	var dst [sha256.Size * 2]byte
	hex.Encode(dst[:], sum[:])
	return string(dst[:])
}

type readerOnly struct{ io.Reader }

func Digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256Pool.Get().(hash.Hash)
	h.Reset()
	bufPtr := digestBufPool.Get().(*[]byte)
	// Hide os.File's io.WriterTo so io.CopyBuffer actually reuses the pooled 128 KiB buffer instead of allocating a 32 KiB buffer per call.
	_, err = io.CopyBuffer(h, readerOnly{f}, *bufPtr)
	digestBufPool.Put(bufPtr)
	if err != nil {
		sha256Pool.Put(h)
		return "", err
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	sha256Pool.Put(h)
	var dst [sha256.Size * 2]byte
	hex.Encode(dst[:], sum[:])
	return string(dst[:]), nil
}

func Binary(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func WriteJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closed := tmp.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	return os.Rename(tmp.Name(), path)
}

func (l Store) Release(id string) string { return filepath.Join(l.Root, "versions", id) }

func isHexDigest(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (l Store) Verify(id string) (Manifest, error) {
	if !isHexDigest(id) {
		return Manifest{}, errors.New("expected the complete build digest")
	}
	return verifyDirectory(l.Release(id), id, false)
}

func (l Store) VerifyDaemon(id string) (Manifest, error) {
	if !isHexDigest(id) {
		return Manifest{}, errors.New("expected the complete build digest")
	}
	return verifyDirectory(l.Release(id), id, true)
}

func verifyDirectory(dir, id string, daemonOnly bool) (Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return Manifest{}, err
	}
	if Hash(raw) != id {
		return Manifest{}, errors.New("release digest changed")
	}
	var m Manifest
	if err = json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	if m.Source != "github.com/yldm-ai/kaji" || m.Platform != runtime.GOOS+"/"+runtime.GOARCH || m.Channel != "development" || len(m.Revision) != 40 {
		return m, errors.New("incompatible development release")
	}
	if _, err := protocol.NegotiateProtocol(protocol.SupportedProtocols(), protocol.AnnouncedProtocols(m.MinProtocol, m.Protocol)); err != nil {
		return m, fmt.Errorf("incompatible development release: %w", err)
	}
	var checkBuf [2]struct {
		name string
		want string
	}
	var checks []struct {
		name string
		want string
	}
	if daemonOnly {
		if m.Component != "" && m.Component != ComponentFull && m.Component != ComponentServer {
			return m, errors.New("incompatible development release component")
		}
		if m.Server == "" {
			return m, errors.New("missing server digest in release manifest")
		}
		checkBuf[0] = struct{ name, want string }{"kaji-cli", m.Server}
		checks = checkBuf[:1]
	} else {
		if m.Component != "" && m.Component != ComponentFull {
			return m, errors.New("incompatible development release component")
		}
		checkBuf[0] = struct{ name, want string }{"kaji", m.App}
		checkBuf[1] = struct{ name, want string }{"kaji-cli", m.Server}
		checks = checkBuf[:2]
	}
	verifyOne := func(name, want string) error {
		file := Binary(dir, name)
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("invalid release file %s", name)
		}
		actual, err := Digest(file)
		if err != nil {
			return err
		}
		if actual != want {
			return fmt.Errorf("checksum mismatch for %s", name)
		}
		return nil
	}
	if len(checks) == 2 {
		var (
			wg   sync.WaitGroup
			err1 error
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			err1 = verifyOne(checks[1].name, checks[1].want)
		}()
		err0 := verifyOne(checks[0].name, checks[0].want)
		wg.Wait()
		if err0 != nil {
			return m, err0
		}
		if err1 != nil {
			return m, err1
		}
		return m, nil
	}
	for _, c := range checks {
		if err := verifyOne(c.name, c.want); err != nil {
			return m, err
		}
	}
	return m, nil
}

func runIn(ctx context.Context, dir string, env []string, program string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, program, args...)
	c.Dir = dir
	c.Env = env
	out, err := c.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", program, err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

// extractGitArchive streams `git archive --format=tar <rev>` directly into `tar -xf -` without writing an intermediate tarball to disk.
func extractGitArchive(ctx context.Context, repo, rev, dst string) error {
	gitCmd := exec.CommandContext(ctx, "git", "archive", "--format=tar", rev)
	gitCmd.Dir = repo
	var gitErr bytes.Buffer
	gitCmd.Stderr = &gitErr

	pipe, err := gitCmd.StdoutPipe()
	if err != nil {
		return err
	}

	tarCmd := exec.CommandContext(ctx, "tar", "-xf", "-")
	tarCmd.Dir = dst
	tarCmd.Stdin = pipe
	var tarOut bytes.Buffer
	tarCmd.Stdout = &tarOut
	tarCmd.Stderr = &tarOut

	if err := gitCmd.Start(); err != nil {
		return fmt.Errorf("git: %w", err)
	}
	if err := tarCmd.Start(); err != nil {
		_ = pipe.Close()
		_ = gitCmd.Wait()
		return fmt.Errorf("tar: %w", err)
	}

	tarErr := tarCmd.Wait()
	gitWaitErr := gitCmd.Wait()
	if gitWaitErr != nil {
		return fmt.Errorf("git: %w: %s", gitWaitErr, gitErr.Bytes())
	}
	if tarErr != nil {
		return fmt.Errorf("tar: %w: %s", tarErr, tarOut.Bytes())
	}
	return nil
}

// Resolve pins the commit before the user confirms a build.
func Resolve(ctx context.Context, directory, ref string) (string, string, error) {
	repo, err := runIn(ctx, directory, nil, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", err
	}
	rev, err := runIn(ctx, repo, nil, "git", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", "", err
	}
	if len(rev) != 40 {
		return "", "", errors.New("expected one Git commit")
	}
	return repo, rev, nil
}

// Pack builds a Git snapshot, so concurrent working tree changes cannot mix revisions.
func (l Store) Pack(ctx context.Context, directory, ref string) (string, error) {
	repo, rev, err := Resolve(ctx, directory, ref)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(l.Root, 0700); err != nil {
		return "", err
	}
	temp, err := os.MkdirTemp(l.Root, ".package-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	src, out := filepath.Join(temp, "source"), filepath.Join(temp, "bin")
	for _, p := range []string{src, out, filepath.Join(l.Root, "versions")} {
		if err = os.MkdirAll(p, 0700); err != nil {
			return "", err
		}
	}
	if err = extractGitArchive(ctx, repo, rev, src); err != nil {
		return "", err
	}
	for _, module := range []string{"kaji", "cli"} {
		data, err := os.ReadFile(filepath.Join(src, "apps", module, "go.mod"))
		if err != nil || !strings.HasPrefix(string(data), "module github.com/yldm-ai/kaji/apps/"+module+"\n") {
			return "", errors.New("expected a Kaji repository")
		}
	}
	m := newManifest(ctx, repo, rev, ComponentFull)
	// Match the physical working directory seen by Go even when the Kaji home is behind a symlink (including /var on macOS).
	src, err = filepath.EvalSymlinks(src)
	if err != nil {
		return "", err
	}
	env := append(os.Environ(), "GOWORK="+filepath.Join(src, "go.work"), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	for _, target := range []struct {
		pkg, name string
		sum       *string
	}{{"kaji", "kaji", &m.App}, {"cli", "kaji-cli", &m.Server}} {
		path := Binary(out, target.name)
		ld := "-X github.com/yldm-ai/kaji/packages/daemon/server.Version=" + Version(m) + " -X github.com/yldm-ai/kaji/packages/daemon/server.Commit=" + rev + " -X main.developmentRevision=" + rev
		// Keep the desktop launcher identity from apps/kaji/nsgo.yaml. CLI trial builds remain isolated from the installed app.
		if l.Desktop && target.pkg == "kaji" {
			const nsgo = " -X github.com/nsgo-dev/nsgo/core."
			ld += nsgo + "appName=Kaji" + nsgo + "appID=dev.yldm.kaji" + nsgo + "appVersion=" + Version(m) + nsgo + "appURLSchemes=kaji,paseo"
		}
		if _, err = runIn(ctx, src, env, "go", "build", "-buildvcs=false", "-trimpath", "-ldflags", ld, "-o", path, "./apps/"+target.pkg); err != nil {
			return "", err
		}
		if *target.sum, err = Digest(path); err != nil {
			return "", err
		}
	}
	return l.Publish(out, m)
}

// PackDaemon builds only the backend CLI/daemon (./apps/cli -> kaji-cli) from a Git snapshot without building the desktop UI.
func (l Store) PackDaemon(ctx context.Context, directory, ref string) (string, error) {
	repo, rev, err := Resolve(ctx, directory, ref)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(l.Root, 0700); err != nil {
		return "", err
	}
	temp, err := os.MkdirTemp(l.Root, ".package-daemon-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	src, out := filepath.Join(temp, "source"), filepath.Join(temp, "bin")
	for _, p := range []string{src, out, filepath.Join(l.Root, "versions")} {
		if err = os.MkdirAll(p, 0700); err != nil {
			return "", err
		}
	}
	if err = extractGitArchive(ctx, repo, rev, src); err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(src, "apps", "cli", "go.mod"))
	if err != nil || !strings.HasPrefix(string(data), "module github.com/yldm-ai/kaji/apps/cli\n") {
		return "", errors.New("expected a Kaji repository")
	}
	m := newManifest(ctx, repo, rev, ComponentServer)
	src, err = filepath.EvalSymlinks(src)
	if err != nil {
		return "", err
	}
	env := append(os.Environ(), "GOWORK="+filepath.Join(src, "go.work"), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	// The archived daemon build must not fetch private dependencies of the desktop app.
	if _, err = runIn(ctx, src, env, "go", "work", "edit", "-dropuse=./apps/kaji"); err != nil {
		return "", err
	}
	path := Binary(out, "kaji-cli")
	ld := "-X github.com/yldm-ai/kaji/packages/daemon/server.Version=" + Version(m) + " -X github.com/yldm-ai/kaji/packages/daemon/server.Commit=" + rev + " -X main.developmentRevision=" + rev
	if _, err = runIn(ctx, src, env, "go", "build", "-buildvcs=false", "-trimpath", "-ldflags", ld, "-o", path, "./apps/cli"); err != nil {
		return "", err
	}
	if m.Server, err = Digest(path); err != nil {
		return "", err
	}
	return l.Publish(out, m)
}

// newManifest describes a build of rev. The desktop app and the daemon are numbered alike, because the app compares its version with that of a selected daemon.
func newManifest(ctx context.Context, repo, rev, component string) Manifest {
	return Manifest{
		Version:        localVersion(ctx, repo, rev),
		Component:      component,
		Revision:       rev,
		Source:         "github.com/yldm-ai/kaji",
		Platform:       runtime.GOOS + "/" + runtime.GOARCH,
		Protocol:       protocol.ProtocolVersion,
		MinProtocol:    protocol.MinProtocolVersion,
		StudioRevision: protocol.StudioProtocolRevision,
		Channel:        "development",
	}
}

func Version(m Manifest) string {
	if m.Version != "" {
		return m.Version
	}
	return "0.1.0-dev." + m.Revision
}

// localVersion numbers a build of rev after the newest release it contains, as .github/scripts/dev-version.sh does for make, so the app does not take it for an older daemon than its own. It is empty when the checkout does not tell.
func localVersion(ctx context.Context, repo, rev string) string {
	project, err := runIn(ctx, repo, nil, "git", "show", rev+":apps/kaji/nsgo.yaml")
	if err != nil {
		return ""
	}
	var p struct{ Version string }
	if yaml.Unmarshal([]byte(project), &p) != nil || p.Version == "" {
		return ""
	}
	described, err := runIn(ctx, repo, nil, "git", "describe", "--tags", "--long", "--match", "v[0-9]*.[0-9]*.[0-9]*.[0-9]*", "--exclude", "*-*", rev)
	if err != nil {
		commits, err := runIn(ctx, repo, nil, "git", "rev-list", "--count", rev)
		if err != nil {
			return ""
		}
		return p.Version + "-dev." + commits
	}
	parts := strings.Split(described, "-")
	if len(parts) != 3 {
		return ""
	}
	next, raised := numbers(strings.TrimPrefix(parts[0], "v")), numbers(p.Version)
	if len(next) != 4 || len(raised) != 4 {
		return ""
	}
	next[3]++
	// A version raised by hand in nsgo.yaml is the next release.
	if slices.Compare(raised, next) > 0 {
		next = raised
	}
	return fmt.Sprintf("%d.%d.%d.%d-dev.%s", next[0], next[1], next[2], next[3], parts[1])
}

// numbers reads the parts of a dotted version, or nothing if one is not a number.
func numbers(version string) []int {
	var out []int
	for part := range strings.SplitSeq(version, ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func (l Store) Publish(out string, m Manifest) (string, error) {
	lock, err := l.PublicationLock()
	if err != nil {
		return "", err
	}
	defer lock.Release()
	if err := os.MkdirAll(filepath.Join(l.Root, "versions"), 0700); err != nil {
		return "", err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(out, "release.json")
	if err := writeFileAtomic(path, raw); err != nil {
		return "", err
	}
	id := Hash(raw)
	daemonOnly := m.Component == ComponentServer
	if _, err = verifyDirectory(out, id, daemonOnly); err != nil {
		return "", err
	}
	dest := l.Release(id)
	if _, err = os.Stat(dest); errors.Is(err, os.ErrNotExist) {
		if err = os.Rename(out, dest); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	} else {
		// Destination already existed; verify it rather than assuming it matches the staged directory.
		if daemonOnly {
			if _, err = l.VerifyDaemon(id); err != nil {
				return "", err
			}
		} else {
			if _, err = l.Verify(id); err != nil {
				return "", err
			}
		}
	}
	return id, WriteJSON(filepath.Join(l.Root, "latest.json"), id)
}

// The release lock protects the interval between moving a package and publishing latest.json. Compilation happens outside both locks.
func (l Store) PublicationLock() (*config.InstanceLock, error) {
	mgr, err := config.Open(filepath.Join(l.Root, "publication"))
	if err != nil {
		return nil, err
	}
	return mgr.AcquireLock()
}
