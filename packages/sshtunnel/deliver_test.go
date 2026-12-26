//go:build !js && !ios && !android

package sshtunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
	out, err := RunDelivered(t.Context(), target, bin, "", "1.0-abc", nil, "rollout", "a b'c")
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
	if out, err := RunDelivered(t.Context(), target, gone, "", "1.0-abc", nil, "rollout", "a b'c"); err != nil || out != want {
		t.Fatalf("%q, %v", out, err)
	}
	// A damaged copy is replaced.
	if err := os.WriteFile(installed, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := RunDelivered(t.Context(), target, bin, "", "1.0-abc", nil, "rollout", "a b'c"); err != nil || out != want {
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
	_, err = RunDelivered(t.Context(), Target{Host: "box"}, LocalBinary{Path: kaji, SHA256: strings.Repeat("0", 64), Size: info.Size()}, "", "bad", nil, "rollout")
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
	if _, err := RunDelivered(t.Context(), Target{Host: "locked-box"}, LocalBinary{Path: kaji}, "", "x", nil); err == nil {
		t.Fatal("delivered to a host that refuses the login")
	}
}

func TestRunDeliveredLetsTheHostDownload(t *testing.T) {
	content := "#!/bin/sh\necho \"ran $*\"\nexit 0\n" + strings.Repeat("\x00\xff binary", 1000)
	served, fail := content, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail || r.URL.Query().Get("sig") != "a&b" {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, served)
	}))
	defer srv.Close()
	sum := sha256.Sum256([]byte(content))
	// The computer that runs the rollout sends nothing itself.
	bin := LocalBinary{Path: filepath.Join(t.TempDir(), "gone"), SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	links := 0
	link := func(context.Context) (string, error) { links++; return srv.URL + "/kaji?sig=a%26b", nil }

	for _, tool := range []string{"curl", "wget"} {
		t.Run(tool, func(t *testing.T) {
			if _, err := exec.LookPath(tool); err != nil {
				t.Skip(tool + " not installed")
			}
			home, _ := setupFakeSSH(t)
			onlyTools(t, tool)
			builds := filepath.Join(home, ".kaji", "daemon-builds")
			served, fail, links = content, false, 0
			for range 2 {
				out, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "good", link, "apply")
				if err != nil || !strings.HasSuffix(out, " apply\n") {
					t.Fatalf("%q, %v", out, err)
				}
			}
			if links != 1 {
				t.Fatalf("asked for %d links, want 1", links)
			}

			refused := func(name string, code BootstrapErrorCode) {
				t.Helper()
				var be *BootstrapError
				_, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", name, link, "apply")
				if !errors.As(err, &be) || be.Code != code || strings.Contains(err.Error(), "sig=") {
					t.Fatalf("error %v, want %s", err, code)
				}
				if _, err := os.Stat(filepath.Join(builds, "versions", name, "kaji-cli")); !os.IsNotExist(err) {
					t.Fatalf("installed: %v", err)
				}
				if left, _ := filepath.Glob(filepath.Join(builds, ".receiving*")); len(left) != 0 {
					t.Fatalf("left behind: %v", left)
				}
			}
			// Whoever can write to the bucket cannot make a host run something else.
			served = strings.Replace(content, "ran", "bad", 1)
			refused("tampered", ErrChecksumMismatch)
			fail = true
			refused("denied", ErrDownloadFailed)
		})
	}

	t.Run("none", func(t *testing.T) {
		setupFakeSSH(t)
		onlyTools(t)
		var be *BootstrapError
		if _, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "x", link); !errors.As(err, &be) || be.Code != ErrNoDownloader {
			t.Fatalf("error %v", err)
		}
		evil := func(context.Context) (string, error) { return "http://x/\"\noutput = /etc/passwd", nil }
		if _, err := RunDelivered(t.Context(), Target{Host: "box"}, bin, "", "x", evil); err == nil || !strings.Contains(err.Error(), "not a valid URL") {
			t.Fatalf("error %v", err)
		}
	})
}

// onlyTools leaves the fake ssh, what deliver.sh always needs, and extra on the PATH.
func onlyTools(t *testing.T, extra ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range append([]string{"ssh", "sh", "bash", "awk", "cat", "chmod", "head", "mkdir", "mv", "rm", "touch", "tr", "sha256sum", "shasum", "openssl", "perl"}, extra...) {
		if path, err := exec.LookPath(tool); err == nil {
			if err := os.Symlink(path, filepath.Join(dir, tool)); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("PATH", dir)
}
