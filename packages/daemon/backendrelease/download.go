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

	"github.com/nsgo-dev/nsgo/updater/component"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const download = "https://github.com/" + Repository + "/releases/download/"

// CanUpdate reports whether a released backend may replace selection t in an app of version app. A local selection stays unless the app's own CLI already runs instead of it.
func CanUpdate(t devrelease.DaemonTarget, app string) bool {
	return t.ID == "" && (t.Binary == "" || t.Repo == Repository) || Superseded(t, app)
}

// Superseded reports whether the CLI bundled with an app of version app runs instead of selection t: the selection is older, or it is a download that only bridged the gap until the desktop installer caught up. A local build of the same or a newer version stays selected, and so does one whose version has no order.
func Superseded(t devrelease.DaemonTarget, app string) bool {
	return older(t.Version, app) || t.Repo == Repository && t.Version == app
}

var releaseHTTP = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) >= 10 {
		return errors.New("invalid backend release redirect")
	}
	return nil
}}

// Check retrieves the companion metadata only after NSGo selects a release for this installation.
func Check(ctx context.Context, key updatekey.PublicKey, version string) (Release, error) {
	return check(ctx, key, version, runtime.GOOS+"/"+runtime.GOARCH)
}

func check(ctx context.Context, key updatekey.PublicKey, version, platform string) (Release, error) {
	tag := Version("v" + version)
	if tag == "" {
		return Release{}, errors.New("invalid release version")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, download+tag+"/"+Index, nil)
	if err != nil {
		return Release{}, err
	}
	resp, err := releaseHTTP.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Release{}, fmt.Errorf("kaji %s is not a published release", version)
	}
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
	return verify(data, tag, platform, key)
}

// targets maps GOOS/GOARCH to the NSGo targets a release signs a CLI for (see backend-release.yml and Sign).
var targets = map[string]string{
	"darwin/arm64":  "macos_arm64",
	"darwin/amd64":  "macos_x64",
	"linux/amd64":   "linux_x64",
	"linux/arm64":   "linux_arm64",
	"windows/amd64": "windows_x64",
}

var componentApp = fmt.Sprintf("dev.yldm.kaji.cli.p%d", protocol.ProtocolVersion)

// Include the protocol in the component identity so an incompatible release is rejected before downloading or executing the CLI.
func verify(data []byte, tag, platform string, key updatekey.PublicKey) (Release, error) {
	return verifyProtocol(data, tag, platform, protocol.ProtocolVersion, key)
}

func app(protocolVersion int) string {
	if protocolVersion == protocol.ProtocolVersion {
		return componentApp
	}
	return fmt.Sprintf("dev.yldm.kaji.cli.p%d", protocolVersion)
}

func verifyProtocol(data []byte, tag, platform string, protocolVersion int, key updatekey.PublicKey) (Release, error) {
	target := targets[platform]
	if target == "" || Version(tag) == "" {
		return Release{}, errors.New("unsupported backend release")
	}
	req := component.Request{
		App:         app(protocolVersion),
		Version:     strings.TrimPrefix(tag, "v"),
		Target:      target,
		ManifestURL: download + tag + "/" + Index,
	}
	binary, err := req.Verify(data, key)
	if err != nil {
		return Release{}, err
	}
	if binary.Size() > MaxSize {
		return Release{}, errors.New("oversized backend executable")
	}
	return Release{Tag: tag, Size: binary.Size(), SHA256: binary.SHA256(), download: binary.Download}, nil
}

// Stage uses NSGo's verified downloader without changing the application's own staged installer.
func (r Release) Stage(ctx context.Context, home string) (devrelease.DaemonTarget, error) {
	var zero devrelease.DaemonTarget
	if Version(r.Tag) == "" || r.Size <= 0 || r.Size > MaxSize || len(r.SHA256) != 64 {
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
	t := devrelease.DaemonTarget{Binary: bin, SHA256: r.SHA256, Version: r.Version(), Protocol: protocol.ProtocolVersion, MinProtocol: protocol.MinProtocolVersion, Repo: Repository}
	if _, _, err = devrelease.VerifyDaemonTarget(home, t); err == nil {
		return t, nil
	}
	if r.download == nil {
		return zero, errors.New("backend cache unavailable without verified NSGo metadata")
	}
	path, err := r.download(ctx, dir)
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
