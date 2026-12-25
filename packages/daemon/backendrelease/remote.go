//go:build !js && !ios && !android

package backendrelease

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// Latest returns the version of the newest published release. It reads where GitHub's page for it redirects, which needs no API access and has no hourly limit.
func Latest(ctx context.Context) (string, error) {
	return latest(ctx, "https://github.com/"+Repository+"/releases/latest")
}

func latest(ctx context.Context, page string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, page, nil)
	if err != nil {
		return "", err
	}
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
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
		key, err := updatekey.ParsePublic(PublicKey)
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
	err = r.write(ctx, f, p)
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if _, err = r.local(f.Name(), p); err != nil {
		return nil, err
	}
	if err = os.Rename(f.Name(), bin); err != nil {
		return nil, err
	}
	return r.local(bin, p)
}

// write copies the published file for p to w. NSGo's downloader has no HTTP client outside a running app, so the CLI cannot use it: https://github.com/nsgo-dev/nsgo/issues/5315
func (r Release) write(ctx context.Context, w io.Writer, p sshtunnel.Platform) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, download+r.Tag+"/kaji-cli-"+p.OS+"-"+p.Arch, nil)
	if err != nil {
		return err
	}
	resp, err := releaseHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("kaji release: %s", resp.Status)
	}
	_, err = io.Copy(w, io.LimitReader(resp.Body, r.Size+1))
	return err
}

// local describes the file at path when it is the signed CLI for p.
func (r Release) local(path string, p sshtunnel.Platform) (*sshtunnel.LocalBinary, error) {
	local, err := sshtunnel.LocalCLI(path, r.Version())
	if err != nil {
		return nil, err
	}
	if local.SHA256 != r.SHA256 || local.Size != r.Size {
		return nil, errors.New("the kaji release does not match its signed hash")
	}
	local.Platform = p
	return local, nil
}
