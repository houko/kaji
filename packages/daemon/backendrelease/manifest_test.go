//go:build !js && !ios && !android

package backendrelease

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSignedCompanion(t *testing.T) {
	for _, alg := range []updatekey.Algorithm{updatekey.Ed25519, updatekey.MLDSA65Ed25519} {
		t.Run(string(alg), func(t *testing.T) {
			signer, err := updatekey.Generate(alg)
			if err != nil {
				t.Fatal(err)
			}
			key, err := Key([]byte("updates:\n  key: " + signer.Public().String() + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			const tag = "v1.2.3"
			name := AssetName(runtime.GOOS, runtime.GOARCH)
			asset := Asset{Size: 4, SHA256: devrelease.Hash([]byte("test"))}
			m := Manifest{Repository: Repository, Tag: tag, Protocol: protocol.ProtocolVersion, Assets: map[string]Asset{name: asset}}
			signed := func(m Manifest) []byte {
				data, err := json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				sig, err := signer.Sign(data)
				if err != nil {
					t.Fatal(err)
				}
				data, err = json.Marshal(Envelope{Payload: data, Signature: sig})
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			data := signed(m)
			if got, err := verify(data, tag, key); err != nil || got != asset {
				t.Fatalf("verify: %+v, %v", got, err)
			}
			if _, err = verify(data, "v1.2.4", key); err == nil {
				t.Fatal("accepted different release")
			}
			other, err := updatekey.Generate(alg)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = verify(data, tag, other.Public()); err == nil {
				t.Fatal("accepted different signer")
			}
			var e Envelope
			if err = json.Unmarshal(data, &e); err != nil {
				t.Fatal(err)
			}
			e.Payload[0] ^= 1
			data, err = json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = verify(data, tag, key); err == nil {
				t.Fatal("accepted tampered metadata")
			}
			bad := m
			bad.Protocol++
			if _, err = verify(signed(bad), tag, key); err == nil {
				t.Fatal("accepted incompatible protocol")
			}
			bad = m
			bad.Assets = map[string]Asset{"other": asset}
			if _, err = verify(signed(bad), tag, key); err == nil {
				t.Fatal("accepted another platform")
			}
		})
	}
}

func TestReleasePolicy(t *testing.T) {
	if _, err := Key([]byte("name: Kaji\n")); err == nil {
		t.Fatal("missing key enabled updates")
	}
	for _, v := range []string{"1.1.0", "1.2.0", "1.3.0/../x", "1.4.0+debug", "", "1.5.0-dev.1"} {
		if Newer(v, "1.2.0") {
			t.Errorf("accepted %q", v)
		}
	}
	if !Newer("1.10.0", "1.2.0") || Newer("1.10.0", "unknown") {
		t.Fatal("version ordering")
	}
	if CanUpdate(devrelease.DaemonTarget{ID: "local"}) || CanUpdate(devrelease.DaemonTarget{Binary: "explicit"}) {
		t.Fatal("would override a local selection")
	}
}

func TestStandaloneDownload(t *testing.T) {
	data := []byte("signed bytes")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	defer srv.Close()
	dir := t.TempDir()
	expected := core.UpdateCheck{Download: srv.URL, Size: int64(len(data)), SHA256: devrelease.Hash(data)}
	for _, size := range []int64{expected.Size - 1, expected.Size + 1, expected.Size} {
		bad := expected
		bad.Size = size
		if size == expected.Size {
			bad.SHA256 = devrelease.Hash(nil)
		}
		if _, err := downloadExecutable(t.Context(), srv.Client(), bad, dir); err == nil {
			t.Fatal("invalid download accepted")
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("failed download left a file")
	}
	path, err := downloadExecutable(t.Context(), srv.Client(), expected, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := devrelease.Digest(path); err != nil || got != expected.SHA256 {
		t.Fatal("wrong downloaded content")
	}
}

func TestReuseOnlyVerifiedFile(t *testing.T) {
	home := t.TempDir()
	store, err := devrelease.DaemonStore(home)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(store.Root, "downloads", "v1.0.0")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := devrelease.Binary(dir, "kaji-cli")
	data := []byte("verified download")
	if err = os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	r := Release{Tag: "v1.0.0", Asset: Asset{SHA256: devrelease.Hash(data), Size: int64(len(data))}}
	target, err := r.Stage(t.Context(), home)
	if err != nil || target.Binary != path {
		t.Fatalf("cache: %+v, %v", target, err)
	}
	if err = os.WriteFile(path, []byte("changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err = devrelease.VerifyDaemonTarget(home, target); err == nil {
		t.Fatal("accepted modified file")
	}
}
