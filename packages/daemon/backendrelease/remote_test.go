//go:build !js && !ios && !android

package backendrelease

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPublicKeyMatchesProject(t *testing.T) {
	project, err := os.ReadFile("../../../apps/kaji/nsgo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	key, err := Key(project)
	if err != nil {
		t.Fatal(err)
	}
	if key.String() != PublicKey {
		t.Fatalf("PublicKey is %s, but nsgo.yaml has %s", PublicKey, key)
	}
}

func TestDevelopmentVersionHasNoRelease(t *testing.T) {
	if ForHost(t.TempDir(), "0.1.0.3-dev.11") != nil {
		t.Error("a development version has a release source")
	}
	if ForHost(t.TempDir(), "0.1.0.3") == nil {
		t.Error("a released version has no release source")
	}
}

func TestFetchForAnotherPlatform(t *testing.T) {
	home := t.TempDir()
	payload := []byte("linux CLI")
	downloads := 0
	serve := payload
	real := releaseHTTP.Transport
	t.Cleanup(func() { releaseHTTP.Transport = real })
	releaseHTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		downloads++
		if want := download + "v1.0.0.0/kaji-cli-linux-"; !strings.HasPrefix(req.URL.String(), want) {
			t.Errorf("requested %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(serve))}, nil
	})
	r := Release{Tag: "v1.0.0.0", SHA256: devrelease.Hash(payload), Size: int64(len(payload))}
	arm := sshtunnel.Platform{OS: "linux", Arch: "arm64"}
	got, err := r.fetch(t.Context(), home, arm)
	if err != nil {
		t.Fatal(err)
	}
	if got.Platform != arm || got.Version != "1.0.0.0" || got.SHA256 != r.SHA256 || got.Size != r.Size {
		t.Fatalf("fetched %+v", got)
	}
	if _, err = r.fetch(t.Context(), home, arm); err != nil || downloads != 1 {
		t.Fatalf("cached file: %d downloads, %v", downloads, err)
	}
	if intel, err := r.fetch(t.Context(), home, sshtunnel.Platform{OS: "linux", Arch: "amd64"}); err != nil || intel.Path == got.Path {
		t.Fatalf("platforms share a file: %+v, %v", intel, err)
	}
	if err = os.WriteFile(got.Path, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = r.fetch(t.Context(), home, arm); err != nil || downloads != 3 {
		t.Fatalf("a changed file must be downloaded again: %d downloads, %v", downloads, err)
	}
	serve = []byte("tampered")
	if err = os.Remove(got.Path); err != nil {
		t.Fatal(err)
	}
	if _, err = r.fetch(t.Context(), home, arm); err == nil {
		t.Fatal("accepted a file without the signed hash")
	}
	if left, err := os.ReadDir(filepath.Dir(got.Path)); err != nil || len(left) != 0 {
		t.Fatalf("a rejected download left %v, %v", left, err)
	}
}

func TestLatest(t *testing.T) {
	to := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to != "" {
			w.Header().Set("Location", to)
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer srv.Close()
	for location, want := range map[string]string{
		"https://github.com/yldm-ai/kaji/releases/tag/v0.1.1.12": "0.1.1.12",
		"https://github.com/yldm-ai/kaji/releases":               "",
		"https://github.com/yldm-ai/kaji/releases/tag/nightly":   "",
		"": "",
	} {
		to = location
		got, err := latest(t.Context(), srv.URL)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("redirect to %q: version %q, %v; want %q", location, got, err, want)
		}
	}
}
