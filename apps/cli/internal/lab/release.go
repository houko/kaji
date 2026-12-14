// Package lab manages opt-in development builds, entirely outside the production Kaji home.
package lab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/yldm/kaji/packages/protocol"
)

type Manifest struct {
	Revision, Source, Platform, App, Server, Channel string
	Protocol                                         int
}

func hash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func binary(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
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

func (l *Lab) release(id string) string { return filepath.Join(l.root, "versions", id) }
func (l *Lab) verify(id string) (Manifest, error) {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 64 {
		return Manifest{}, errors.New("expected the complete build digest")
	}
	return verifyDirectory(l.release(id), id)
}
func verifyDirectory(dir, id string) (Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return Manifest{}, err
	}
	if hash(raw) != id {
		return Manifest{}, errors.New("release digest changed")
	}
	var m Manifest
	if err = json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	if m.Source != "github.com/yldm/kaji" || m.Platform != runtime.GOOS+"/"+runtime.GOARCH || m.Channel != "development" || m.Protocol != protocol.ProtocolVersion || len(m.Revision) != 40 {
		return m, errors.New("incompatible development release")
	}
	for name, want := range map[string]string{"kaji": m.App, "kaji-cli": m.Server} {
		file := binary(dir, name)
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() {
			return m, fmt.Errorf("invalid release file %s", name)
		}
		actual, err := digest(file)
		if err != nil {
			return m, err
		}
		if actual != want {
			return m, fmt.Errorf("checksum mismatch for %s", name)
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

// pack builds a Git snapshot, so concurrent working tree changes cannot mix revisions.
func (l *Lab) pack(ctx context.Context, ref string) (string, error) {
	repo, err := runIn(ctx, "", nil, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	rev, err := runIn(ctx, repo, nil, "git", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	if len(rev) != 40 {
		return "", errors.New("expected one Git commit")
	}
	temp, err := os.MkdirTemp(l.root, ".package-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	src, out := filepath.Join(temp, "source"), filepath.Join(temp, "bin")
	for _, p := range []string{src, out, filepath.Join(l.root, "versions")} {
		if err = os.MkdirAll(p, 0700); err != nil {
			return "", err
		}
	}
	archive := filepath.Join(temp, "code.tar")
	if _, err = runIn(ctx, repo, nil, "git", "archive", "--format=tar", "-o", archive, rev); err != nil {
		return "", err
	}
	if _, err = runIn(ctx, src, nil, "tar", "-xf", archive); err != nil {
		return "", err
	}
	for _, module := range []string{"kaji", "cli"} {
		data, err := os.ReadFile(filepath.Join(src, "apps", module, "go.mod"))
		if err != nil || !strings.HasPrefix(string(data), "module github.com/yldm/kaji/apps/"+module+"\n") {
			return "", errors.New("expected a Kaji repository")
		}
	}
	m := Manifest{Revision: rev, Source: "github.com/yldm/kaji", Platform: runtime.GOOS + "/" + runtime.GOARCH, Protocol: protocol.ProtocolVersion, Channel: "development"}
	env := append(os.Environ(), "GOWORK="+filepath.Join(src, "go.work"), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	for _, target := range []struct {
		pkg, name string
		sum       *string
	}{{"kaji", "kaji", &m.App}, {"cli", "kaji-cli", &m.Server}} {
		path := binary(out, target.name)
		ld := "-X github.com/yldm/kaji/packages/daemon/server.Version=" + version(m) + " -X main.developmentRevision=" + rev
		if _, err = runIn(ctx, src, env, "go", "build", "-buildvcs=false", "-trimpath", "-ldflags", ld, "-o", path, "./apps/"+target.pkg); err != nil {
			return "", err
		}
		if *target.sum, err = digest(path); err != nil {
			return "", err
		}
	}
	return l.publish(out, m)
}

func version(m Manifest) string { return "0.1.0-dev." + m.Revision }

func (l *Lab) publish(out string, m Manifest) (string, error) {
	lock, err := l.publicationLock()
	if err != nil {
		return "", err
	}
	defer lock.Release()
	path := filepath.Join(out, "release.json")
	if err := writeJSON(path, m); err != nil {
		return "", err
	}
	id, err := digest(path)
	if err != nil {
		return "", err
	}
	if _, err = verifyDirectory(out, id); err != nil {
		return "", err
	}
	if _, err = os.Stat(l.release(id)); errors.Is(err, os.ErrNotExist) {
		if err = os.Rename(out, l.release(id)); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if _, err = l.verify(id); err != nil {
		return "", err
	}
	return id, writeJSON(filepath.Join(l.root, "latest.json"), id)
}
