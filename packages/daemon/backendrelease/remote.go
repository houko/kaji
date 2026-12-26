//go:build !js && !ios && !android

package backendrelease

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

var (
	parsePublicKey = sync.OnceValues(func() (updatekey.PublicKey, error) {
		return updatekey.ParsePublic(PublicKey)
	})
	downloadBufPool = sync.Pool{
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
	latestHTTP = &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
)

type fileHashWriter struct {
	f *os.File
	h hash.Hash
}

func (w fileHashWriter) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	if n > 0 {
		_, _ = w.h.Write(p[:n])
	}
	return n, err
}

// Latest returns the version of the newest published release. It reads where GitHub's page for it redirects, which needs no API access and has no hourly limit.
func Latest(ctx context.Context) (string, error) {
	return latest(ctx, "https://github.com/"+Repository+"/releases/latest")
}

func latest(ctx context.Context, page string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, page, nil)
	if err != nil {
		return "", err
	}
	resp, err := latestHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	to, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("newest kaji release: %s", resp.Status)
	}
	tag := Version(path.Base(to.Path))
	if tag == "" {
		return "", fmt.Errorf("newest kaji release: unexpected address %s", to)
	}
	return tag[1:], nil
}

// ForHost returns the release source of SSH host setup: it fetches the signed CLI of version for the host's platform into home's cache. It is nil for a development version, which has no release.
func ForHost(home, version string) func(context.Context, sshtunnel.Platform) (*sshtunnel.LocalBinary, error) {
	if Version("v"+version) == "" {
		return nil
	}
	return func(ctx context.Context, p sshtunnel.Platform) (*sshtunnel.LocalBinary, error) {
		key, err := parsePublicKey()
		if err != nil {
			return nil, err
		}
		r, err := check(ctx, key, version, p.String())
		if err != nil {
			return nil, err
		}
		return r.fetch(ctx, home, p)
	}
}

// fetch downloads the CLI unless the cached one still has the signed hash. Its directory names the platform, apart from Stage's file for this machine.
func (r Release) fetch(ctx context.Context, home string, p sshtunnel.Platform) (*sshtunnel.LocalBinary, error) {
	store, err := devrelease.DaemonStore(home)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(store.Root, "downloads", r.Tag, p.OS+"-"+p.Arch)
	bin := filepath.Join(dir, "kaji-cli")
	if local, err := r.local(bin, p); err == nil {
		return local, nil
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	h := sha256Pool.Get().(hash.Hash)
	h.Reset()
	n, writeErr := r.write(ctx, fileHashWriter{f: f, h: h}, p)
	var sumBuf [sha256.Size]byte
	var hexBuf [sha256.Size * 2]byte
	hex.Encode(hexBuf[:], h.Sum(sumBuf[:0]))
	sha256Pool.Put(h)
	if err = errors.Join(writeErr, f.Close()); err != nil {
		return nil, err
	}
	if n != r.Size || string(hexBuf[:]) != r.SHA256 {
		return nil, errors.New("the kaji release does not match its signed hash")
	}
	if err = os.Rename(f.Name(), bin); err != nil {
		return nil, err
	}
	return &sshtunnel.LocalBinary{
		Path:     bin,
		Platform: p,
		Version:  r.Version(),
		SHA256:   r.SHA256,
		Size:     n,
	}, nil
}

// write copies the published file for p to w. NSGo's downloader has no HTTP client outside a running app, so the CLI cannot use it: https://github.com/nsgo-dev/nsgo/issues/5315
func (r Release) write(ctx context.Context, w io.Writer, p sshtunnel.Platform) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, download+r.Tag+"/kaji-cli-"+p.OS+"-"+p.Arch, nil)
	if err != nil {
		return 0, err
	}
	resp, err := releaseHTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("kaji release: %s", resp.Status)
	}
	bufPtr := downloadBufPool.Get().(*[]byte)
	defer downloadBufPool.Put(bufPtr)
	return io.CopyBuffer(w, io.LimitReader(resp.Body, r.Size+1), *bufPtr)
}

// local describes the file at path when it is the signed CLI for p.
func (r Release) local(path string, p sshtunnel.Platform) (*sshtunnel.LocalBinary, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != r.Size {
		return nil, errors.New("the kaji release does not match its signed hash")
	}
	sum, err := devrelease.Digest(path)
	if err != nil {
		return nil, err
	}
	if sum != r.SHA256 {
		return nil, errors.New("the kaji release does not match its signed hash")
	}
	return &sshtunnel.LocalBinary{
		Path:     path,
		Platform: p,
		Version:  r.Version(),
		SHA256:   sum,
		Size:     info.Size(),
	}, nil
}
