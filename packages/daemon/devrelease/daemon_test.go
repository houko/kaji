//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDaemonSelectionAndVerify(t *testing.T) {
	home := t.TempDir()
	st, err := DaemonStore(home)
	if err != nil {
		t.Fatal(err)
	}

	// Publish a valid server-only release.
	stage := t.TempDir()
	binData := []byte("#!/bin/sh\necho ok\n")
	binPath := Binary(stage, "kaji-cli")
	if err := os.WriteFile(binPath, binData, 0o755); err != nil {
		t.Fatal(err)
	}
	rev := strings.Repeat("a", 40)
	m := Manifest{
		Component:      ComponentServer,
		Revision:       rev,
		Source:         "github.com/yldm-ai/kaji",
		Platform:       runtime.GOOS + "/" + runtime.GOARCH,
		Server:         Hash(binData),
		Channel:        "development",
		Protocol:       protocol.ProtocolVersion,
		StudioRevision: protocol.StudioProtocolRevision,
	}
	id, err := st.Publish(stage, m)
	if err != nil {
		t.Fatalf("Publish server-only release: %v", err)
	}

	// VerifyDaemon succeeds, while full Verify rejects a server-only release.
	gotM, err := st.VerifyDaemon(id)
	if err != nil {
		t.Fatalf("VerifyDaemon: %v", err)
	}
	if gotM.Component != ComponentServer || gotM.Server != m.Server || gotM.StudioRevision != protocol.StudioProtocolRevision {
		t.Fatalf("unexpected manifest: %+v", gotM)
	}
	if _, err := st.Verify(id); err == nil {
		t.Fatal("Verify accepted a server-only release")
	}

	// Select first daemon release.
	first := DaemonTarget{
		ID:       id,
		Binary:   Binary(st.Release(id), "kaji-cli"),
		SHA256:   m.Server,
		Revision: rev,
		Version:  Version(m),
		Protocol: protocol.ProtocolVersion,
	}
	sel, err := SelectDaemon(home, first)
	if err != nil {
		t.Fatalf("SelectDaemon first: %v", err)
	}
	if sel.Current != first || sel.Previous != (DaemonTarget{}) {
		t.Fatalf("first selection = %+v", sel)
	}
	ver, active, ok := SelectedDaemon(home)
	if !ok || ver != Version(m) || active != first.Binary {
		t.Fatalf("SelectedDaemon = (%q, %q, %v)", ver, active, ok)
	}
	if ActiveDaemonBinary(home) != first.Binary {
		t.Fatalf("ActiveDaemonBinary = %q, want %q", ActiveDaemonBinary(home), first.Binary)
	}

	// Select a standalone binary (like `kaji daemon swap <binary>`).
	standalone := filepath.Join(t.TempDir(), "kaji-custom")
	standaloneData := []byte("#!/bin/sh\necho custom\n")
	if err := os.WriteFile(standalone, standaloneData, 0o755); err != nil {
		t.Fatal(err)
	}
	second := DaemonTarget{
		Binary:   standalone,
		SHA256:   Hash(standaloneData),
		Version:  "0.2.0",
		Protocol: protocol.ProtocolVersion,
	}
	sel, err = SelectDaemon(home, second)
	if err != nil {
		t.Fatalf("SelectDaemon second: %v", err)
	}
	if sel.Current != second || sel.Previous != first {
		t.Fatalf("second selection = %+v", sel)
	}
	if got := ActiveDaemonBinary(home); got != standalone {
		t.Fatalf("ActiveDaemonBinary = %q, want %q", got, standalone)
	}

	// Corrupt the standalone binary -> ActiveDaemonBinary refuses it.
	if err := os.WriteFile(standalone, []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ActiveDaemonBinary(home); got != "" {
		t.Fatalf("tampered binary accepted: %q", got)
	}

	// Protocol mismatch -> ActiveDaemonBinary refuses it.
	badProto := DaemonTarget{
		Binary:   standalone,
		SHA256:   Hash([]byte("tampered")),
		Version:  "0.3.0",
		Protocol: protocol.ProtocolVersion + 99,
	}
	if _, err := SelectDaemon(home, badProto); err != nil {
		t.Fatal(err)
	}
	if got := ActiveDaemonBinary(home); got != "" {
		t.Fatalf("protocol mismatch binary accepted: %q", got)
	}
}

// The version of a packed daemon must match the one make gives a local build of the same commit.
func TestLocalVersionMatchesMake(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	script, err := filepath.Abs("../../../.github/scripts/dev-version.sh")
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if _, err := runIn(t.Context(), repo, nil, "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(version string) {
		t.Helper()
		dir := filepath.Join(repo, "apps", "kaji")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "nsgo.yaml"), []byte("name: Kaji\nversion: "+version+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", ".")
		git("commit", "--allow-empty", "-m", "change")
	}
	check := func(want string) {
		t.Helper()
		made, err := runIn(t.Context(), repo, nil, bash, script, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		if got := localVersion(t.Context(), repo, "HEAD"); got != want || made != want {
			t.Errorf("packed %q, make %q, want %q", got, made, want)
		}
		for _, component := range []string{ComponentFull, ComponentServer} {
			if got := Version(newManifest(t.Context(), repo, "HEAD", component)); got != want {
				t.Errorf("%s package has version %q, want %q", component, got, want)
			}
		}
	}
	git("init")
	commit("0.1.0.1")
	check("0.1.0.1-dev.1")
	git("tag", "v0.1.0.9")
	check("0.1.0.10-dev.0")
	commit("0.1.0.1")
	git("tag", "v0.1.0.10-beta")
	check("0.1.0.10-dev.1")
	commit("0.2.0.0")
	check("0.2.0.0-dev.2")
}

func TestPackAndProbeDaemon(t *testing.T) {
	// PackDaemon compiles the whole CLI, which takes minutes on a busy machine with a cold build cache.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repo, rev, err := Resolve(ctx, wd, "HEAD")
	if err != nil {
		t.Fatalf("Resolve repo: %v", err)
	}
	st := Store{Root: filepath.Join(t.TempDir(), "daemon-builds")}
	id, err := st.PackDaemon(ctx, repo, rev)
	if err != nil {
		t.Fatalf("PackDaemon: %v", err)
	}
	m, err := st.VerifyDaemon(id)
	if err != nil {
		t.Fatalf("VerifyDaemon: %v", err)
	}
	if m.Component != ComponentServer || m.App != "" || m.Server == "" || m.Revision != rev || m.Protocol != protocol.ProtocolVersion || m.StudioRevision != protocol.StudioProtocolRevision {
		t.Fatalf("unexpected PackDaemon manifest: %+v", m)
	}
	if want := localVersion(ctx, repo, rev); want == "" || Version(m) != want {
		t.Fatalf("packed version %q, want %q", Version(m), want)
	}
	if _, err := os.Stat(Binary(st.Release(id), "kaji")); !os.IsNotExist(err) {
		t.Fatalf("PackDaemon should not build desktop kaji binary, stat err = %v", err)
	}
	if err := st.ProbeDaemon(ctx, id); err != nil {
		t.Fatalf("ProbeDaemon: %v", err)
	}
}
