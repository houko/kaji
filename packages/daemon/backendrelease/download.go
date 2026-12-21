//go:build !js && !ios && !android

package backendrelease

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/mod/semver"
)

const download = "https://github.com/" + Repository + "/releases/download/"

func CanUpdate(t devrelease.DaemonTarget) bool {
	return t.ID == "" && (t.Binary == "" || t.Repo == Repository)
}

// Newer accepts only NSGo's offered version, never a URL from the network or a development build.
func Newer(offered, current string) bool {
	v := Version("v" + offered)
	floor := "v" + strings.TrimPrefix(current, "v")
	return v != "" && semver.IsValid(floor) && semver.Compare(v, floor) > 0
}

// Check retrieves the companion metadata only after NSGo selects a release for this installation.
func Check(ctx context.Context, client *http.Client, key updatekey.PublicKey, version string) (Release, error) {
	tag := Version("v" + version)
	if tag == "" {
		return Release{}, errors.New("invalid release version")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, download+tag+"/"+Index, nil)
	if err != nil {
		return Release{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("backend metadata: %s", resp.Status)
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return Release{}, err
	}
	if len(data) > limit {
		return Release{}, errors.New("oversized backend metadata")
	}
	asset, err := verify(data, tag, key)
	if err != nil {
		return Release{}, err
	}
	return Release{Tag: tag, Asset: asset}, nil
}

// Stage uses NSGo's verified downloader without changing the application's own staged installer.
func (r Release) Stage(ctx context.Context, home string) (devrelease.DaemonTarget, error) {
	var zero devrelease.DaemonTarget
	if Version(r.Tag) == "" || r.Asset.Size <= 0 || r.Asset.Size > MaxSize {
		return zero, errors.New("invalid backend release")
	}
	store, err := devrelease.DaemonStore(home)
	if err != nil {
		return zero, err
	}
	dir := filepath.Join(store.Root, "downloads", r.Tag)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return zero, err
	}
	bin := devrelease.Binary(dir, "kaji-cli")
	t := devrelease.DaemonTarget{Binary: bin, SHA256: r.Asset.SHA256, Version: r.Version(), Protocol: protocol.ProtocolVersion, Repo: Repository}
	if _, _, err = devrelease.VerifyDaemonTarget(home, t); err == nil {
		return t, nil
	}
	check := core.UpdateCheck{App: "kaji-cli", Version: r.Version(), Download: download + r.Tag + "/" + AssetName(runtime.GOOS, runtime.GOARCH), Size: r.Asset.Size, SHA256: r.Asset.SHA256}
	path, err := core.DownloadUpdate(ctx, check, dir, nil)
	if err != nil {
		return zero, err
	}
	defer os.Remove(path)
	if err = os.Chmod(path, 0700); err != nil {
		return zero, err
	}
	if err = os.Rename(path, bin); err != nil {
		return zero, err
	}
	return t, nil
}
