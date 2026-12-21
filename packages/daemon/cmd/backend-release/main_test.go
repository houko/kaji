package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

func TestSignPackagedCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	key, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("apps/kaji/nsgo.yaml", "updates:\n  key: "+key.Public().String()+"\n")
	for _, file := range []string{"macos_arm64/Kaji.app/Contents/MacOS/kaji-cli", "windows_x64/kaji-cli.exe", "linux_x64/kaji-cli"} {
		write("dist/Kaji-1.0.0-"+file, file)
	}
	if err := os.Mkdir("dist/releases", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NSGO_UPDATES_KEY", "")
	if sign("v1.0.0", "dist") == nil {
		t.Fatal("published unsigned release")
	}
	other, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NSGO_UPDATES_KEY", other.String())
	if sign("v1.0.0", "dist") == nil {
		t.Fatal("published with unrelated signer")
	}
	t.Setenv("NSGO_UPDATES_KEY", other.String()+" "+key.String())
	if err := sign("v1.0.0", "dist"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("dist/releases", backendrelease.Index))
	if err != nil {
		t.Fatal(err)
	}
	var e backendrelease.Envelope
	if json.Unmarshal(data, &e) != nil || !key.Public().Verify(e.Payload, e.Signature) {
		t.Fatal("invalid release signature")
	}
	var m backendrelease.Manifest
	if json.Unmarshal(e.Payload, &m) != nil || m.Tag != "v1.0.0" || len(m.Assets) != 3 {
		t.Fatal("incomplete signed release")
	}
	for file, a := range m.Assets {
		data, err := os.ReadFile(filepath.Join("dist/releases", file))
		if err != nil || devrelease.Hash(data) != a.SHA256 || int64(len(data)) != a.Size {
			t.Errorf("wrong asset %s", file)
		}
	}
}
