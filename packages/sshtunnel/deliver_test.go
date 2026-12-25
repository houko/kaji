//go:build !js && !ios && !android

package sshtunnel

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunDeliveredSendsABuildOnce(t *testing.T) {
	home, _ := setupFakeSSH(t)
	t.Setenv("KAJI_HOST", "somewhere:1")
	// Bytes after the script show that the binary arrives whole.
	content := "#!/bin/sh\necho \"host=${KAJI_HOST:-none}\"\nfor a in \"$@\"; do echo \"[$a]\"; done\nexit 0\n" + strings.Repeat("\x00\xff binary", 1000)
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	bin := LocalBinary{Path: path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	target := Target{Host: "box"}
	want := "host=none\n[--home]\n[" + home + "/.kaji]\n[rollout]\n[a b'c]\n"
	out, err := RunDelivered(t.Context(), target, bin, "1.0-abc", "rollout", "a b'c")
	if err != nil || out != want {
		t.Fatalf("%q, %v", out, err)
	}
	installed := filepath.Join(home, ".kaji", "daemon-builds", "versions", "1.0-abc", "kaji-cli")
	if got, err := os.ReadFile(installed); err != nil || string(got) != content {
		t.Fatalf("installed %d bytes, %v", len(got), err)
	}

	// The second time nothing is sent.
	gone := bin
	gone.Path = filepath.Join(t.TempDir(), "gone")
	if out, err := RunDelivered(t.Context(), target, gone, "1.0-abc", "rollout", "a b'c"); err != nil || out != want {
		t.Fatalf("%q, %v", out, err)
	}
	// A damaged copy is replaced.
	if err := os.WriteFile(installed, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := RunDelivered(t.Context(), target, bin, "1.0-abc", "rollout", "a b'c"); err != nil || out != want {
		t.Fatalf("%q, %v", out, err)
	}
}

func TestRunDeliveredRefusesADamagedTransfer(t *testing.T) {
	home, kaji := setupFakeSSH(t)
	info, err := os.Stat(kaji)
	if err != nil {
		t.Fatal(err)
	}
	var be *BootstrapError
	_, err = RunDelivered(t.Context(), Target{Host: "box"}, LocalBinary{Path: kaji, SHA256: strings.Repeat("0", 64), Size: info.Size()}, "bad", "rollout")
	if !errors.As(err, &be) || be.Code != "checksum_mismatch" {
		t.Fatalf("error %v", err)
	}
	builds := filepath.Join(home, ".kaji", "daemon-builds")
	if _, err := os.Stat(filepath.Join(builds, "versions", "bad", "kaji-cli")); !os.IsNotExist(err) {
		t.Fatalf("a damaged build was installed: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(builds, ".receiving*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if _, err := RunDelivered(t.Context(), Target{Host: "locked-box"}, LocalBinary{Path: kaji}, "x"); err == nil {
		t.Fatal("delivered to a host that refuses the login")
	}
}
