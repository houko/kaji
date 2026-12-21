// Package backendrelease defines the signed release index shared by the publisher and desktop clients.
package backendrelease

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"go.yaml.in/yaml/v3"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/mod/semver"
)

const (
	Repository = "yldm-ai/kaji"
	Index      = "kaji-backend.json"
	MaxSize    = 256 << 20
)

// NSGo has no standalone CLI package kind yet (https://github.com/nsgo-dev/nsgo/issues/5315). Use the app's existing trust root for the companion executable.
func Key(project []byte) (updatekey.PublicKey, error) {
	var p struct{ Updates struct{ Key string } }
	if err := yaml.Unmarshal(project, &p); err != nil {
		return updatekey.PublicKey{}, err
	}
	return updatekey.ParsePublic(p.Updates.Key)
}

type Asset struct {
	Size   int64
	SHA256 string
}

type Manifest struct {
	Repository string
	Tag        string
	Protocol   int
	Assets     map[string]Asset
}

type Envelope struct {
	Payload   []byte
	Signature []byte
}

type Release struct {
	Tag   string
	Asset Asset
}

func (r Release) Version() string { return strings.TrimPrefix(Version(r.Tag), "v") }

// Version accepts canonical desktop release tags, never arbitrary download paths.
func Version(tag string) string {
	v := tag
	if !semver.IsValid(v) || semver.Canonical(v) != v {
		return ""
	}
	if pre := semver.Prerelease(v); pre != "" && pre != "-beta" && !strings.HasPrefix(pre, "-beta.") {
		return ""
	}
	return v
}

func AssetName(os, arch string) string {
	name := "kaji-cli-" + os + "-" + arch
	if os == "windows" {
		name += ".exe"
	}
	return name
}

func verify(data []byte, tag string, key updatekey.PublicKey) (Asset, error) {
	var e Envelope
	if json.Unmarshal(data, &e) != nil || !key.Verify(e.Payload, e.Signature) {
		return Asset{}, errors.New("invalid backend release signature")
	}
	var m Manifest
	if json.Unmarshal(e.Payload, &m) != nil || m.Repository != Repository || m.Tag != tag || Version(tag) == "" || m.Protocol != protocol.ProtocolVersion {
		return Asset{}, fmt.Errorf("unexpected or incompatible backend release %q", tag)
	}
	a, ok := m.Assets[AssetName(runtime.GOOS, runtime.GOARCH)]
	if !ok || a.Size <= 0 || a.Size > MaxSize || len(a.SHA256) != 64 {
		return Asset{}, errors.New("invalid or missing backend for this platform")
	}
	return a, nil
}
