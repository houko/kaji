//go:build !js && !ios && !android

package backendrelease

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Exercise the actual release command rather than duplicating NSGo's manifest encoding.
func TestSignedCompanion(t *testing.T) {
	dir := t.TempDir()
	key, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NSGO_UPDATES_KEY", key.String())
	payload := []byte("bundled CLI")
	bin := filepath.Join(dir, "kaji-cli")
	if err := os.WriteFile(bin, payload, 0700); err != nil {
		t.Fatal(err)
	}
	sign := func(version int) []byte {
		t.Helper()
		out := filepath.Join(dir, fmt.Sprintf("backend-%d.yaml", version))
		cmd := exec.CommandContext(t.Context(), "go", "tool", "nsgo", "sign", "updates", "-o", out, "-app", fmt.Sprintf("dev.yldm.kaji.cli.p%d", version), "-version", "1.2.0.3", "linux_x64:binary="+bin, "linux_arm64:binary="+bin, "macos_arm64:binary="+bin, "macos_x64:binary="+bin, "windows_x64:binary="+bin)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sign updates: %v: %s", err, output)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := sign(protocol.ProtocolVersion)
	for platform := range targets {
		if _, err := verify(data, "v1.2.0.3", platform, key.Public()); err != nil {
			t.Errorf("%s: %v", platform, err)
		}
	}
	if _, err := verify(data, "v1.2.0.3", "windows/arm64", key.Public()); err == nil {
		t.Fatal("accepted a platform without a release")
	}
	const host = "linux/arm64"
	got, err := verify(data, "v1.2.0.3", host, key.Public())
	if err != nil {
		t.Fatal(err)
	}
	if got.Version() != "1.2.0.3" || got.Size != int64(len(payload)) || got.SHA256 != devrelease.Hash(payload) || got.download == nil {
		t.Fatal("wrong command selected")
	}
	if _, err := verify(data, "v1.2.0.4", host, key.Public()); err == nil {
		t.Fatal("accepted another version")
	}
	if _, err := verify(sign(protocol.ProtocolVersion+1), "v1.2.0.3", host, key.Public()); err == nil {
		t.Fatal("accepted another protocol")
	}
	other, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verify(data, "v1.2.0.3", host, other.Public()); err == nil {
		t.Fatal("accepted another signer")
	}
}

func TestReleasePolicy(t *testing.T) {
	if _, err := Key([]byte("name: Kaji\n")); err == nil {
		t.Fatal("missing key enabled updates")
	}
	for _, v := range []string{"1.1.0.0", "1.2.0.0", "1.3.0.0/../x", "1.4.0.0+debug", "", "1.5.0.0-dev.1", "1.6.0"} {
		if Newer(v, "1.2.0.0") {
			t.Errorf("accepted %q", v)
		}
	}
	if !Newer("1.10.0.0", "1.2.0.0") || Newer("1.10.0.0", "unknown") {
		t.Fatal("version ordering")
	}
	ordered := []string{"0.1.0.0", "0.1.0.1-beta", "0.1.0.1-beta.2", "0.1.0.1", "0.1.0.2", "0.1.0.10", "0.1.1.0", "0.1.1.3", "0.2.0.0"}
	for i, older := range ordered {
		for j, newer := range ordered {
			if got := Newer(newer, older); got != (j > i) {
				t.Errorf("Newer(%q, %q) = %v", newer, older, got)
			}
		}
	}
	for _, v := range []string{"0.1.0", "0.1.0.01", "0.1.0.", "0.1.0.1.1", "0.1.0.x", "0.1.0.1+debug", "0.1.0.1-dev.1", "0.1.0.1/../x"} {
		if Version("v"+v) != "" {
			t.Errorf("accepted %q", v)
		}
	}
	if CanUpdate(devrelease.DaemonTarget{ID: "local"}, "0.1.0.4") || CanUpdate(devrelease.DaemonTarget{Binary: "explicit", Version: "0.1.0.4"}, "0.1.0.4") {
		t.Fatal("would override a local selection")
	}
	if !CanUpdate(devrelease.DaemonTarget{}, "0.1.0.4") || !CanUpdate(devrelease.DaemonTarget{Binary: "explicit", Version: "0.1.0"}, "0.1.0.4") {
		t.Fatal("a selection that no longer runs blocks updates")
	}
}

func TestSuperseded(t *testing.T) {
	for _, tc := range []struct {
		pinned, app string
		want        bool
	}{
		{"0.1.0", "0.1.0.4", true},
		{"0.1.0.3", "0.1.0.4", true},
		{"0.1.0.4-dev.7", "0.1.0.4", true},
		{"0.1.0.4-beta", "0.1.0.4", true},
		{"0.1.0.9", "0.1.0.10", true},
		{"0.1.0-dev.b70fe4cc50722d5eb70fe4cc50722d5eb70fe4cc", "0.1.0.4", true},
		{"0.1.0-dev.0070fe4cc50722d5eb70fe4cc50722d5eb70fe41", "0.1.0-dev.b70fe4cc50722d5eb70fe4cc50722d5eb70fe4cc", false},
		{"0.1.0-dev.0123456789012345678901234567890123456789", "0.1.0.4", true},
		{"0.1.0.5-dev.2", "0.1.0.5-dev.11", true},
		{"0.1.0.4", "0.1.0.4", false},
		{"0.1.0", "0.1.0.0", false},
		{"0.1.0.5-dev.11", "0.1.0.4", false},
		{"0.1.0.5", "0.1.0.4", false},
		{"0.2.0", "0.1.0.4", false},
		{"", "0.1.0.4", false},
		{"custom", "0.1.0.4", false},
		{"0.1.0", "", false},
		{"0.1.0", "dev", false},
		{"0.1.0.x", "0.1.0.4", false},
	} {
		if got := Superseded(devrelease.DaemonTarget{Binary: "kaji", Version: tc.pinned}, tc.app); got != tc.want {
			t.Errorf("local %q in app %q: superseded %v, want %v", tc.pinned, tc.app, got, tc.want)
		}
	}
	download := devrelease.DaemonTarget{Binary: "kaji", Repo: Repository, Version: "0.1.0.4"}
	if !Superseded(download, "0.1.0.4") || Superseded(download, "0.1.0.3") {
		t.Error("a download is needed only until the app has its version")
	}
}

func TestDowngrade(t *testing.T) {
	const commit, other = "b70fe4cc50722d5eb70fe4cc50722d5eb70fe4cc", "0070fe4cc50722d5eb70fe4cc50722d5eb70fe41"
	for _, tc := range []struct {
		running, next string
		want          bool
	}{
		{"0.1.0.5", "0.1.0.4", true},
		{"0.1.0.10", "0.1.0.9", true},
		{"0.1.0.5", "0.1.0", true},
		{"0.1.0.5", "0.1.0.5-beta", true},
		{"0.1.0.5-dev.3", "0.1.0.4", true},
		{"0.1.0.5", "0.1.0.5-dev.3", true},
		{"0.1.0.4", "0.1.0.4", false},
		{"0.1.0.4", "0.1.0.5", false},
		{"0.1.0.4", "0.1.0.5-dev.3", false},
		// Development builds replace each other in any order.
		{"0.1.0.5-dev.11", "0.1.0.5-dev.2", false},
		{"0.1.0.6-dev.1", "0.1.0.5-dev.40", false},
		{"0.1.0-dev." + commit, "0.1.0-dev." + other, false},
		{"0.1.0.5", "0.1.0-dev." + commit, false},
		{"0.1.0.5", "0.1.0-dev", false},
		{"0.2.0-dev." + commit, "0.1.0.5", false},
		{"", "0.1.0.4", false},
		{"0.1.0.5", "", false},
		{"custom", "0.1.0.4", false},
	} {
		if got := Downgrade(tc.running, tc.next); got != tc.want {
			t.Errorf("Downgrade(%q, %q) = %v", tc.running, tc.next, got)
		}
	}
}

func TestReuseOnlyVerifiedFile(t *testing.T) {
	home := t.TempDir()
	store, err := devrelease.DaemonStore(home)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(store.Root, "downloads", "v1.0.0.0")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := devrelease.Binary(dir, "kaji-cli")
	data := []byte("verified download")
	if err = os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	r := Release{Tag: "v1.0.0.0", SHA256: devrelease.Hash(data), Size: int64(len(data))}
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
