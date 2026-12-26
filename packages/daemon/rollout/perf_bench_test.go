//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func benchBuild() Build {
	bins := make(map[string]devrelease.PlatformBinary, len(protocol.RolloutPlatforms))
	for i, p := range protocol.RolloutPlatforms {
		bins[p] = devrelease.PlatformBinary{
			Path:   "/tmp/builds/" + fileName(p),
			SHA256: fmt.Sprintf("%064x", i+1),
			Size:   24 << 20,
		}
	}
	return Build{
		Commit:   "0123456789abcdef0123456789abcdef01234567",
		Version:  "0.2.0.12-dev.5",
		Binaries: bins,
	}
}

func BenchmarkBuildUploadID(b *testing.B) {
	bld := benchBuild()
	b.ReportAllocs()
	for b.Loop() {
		id := bld.uploadID()
		if len(id) != 25 {
			b.Fatalf("id=%q", id)
		}
	}
}

func BenchmarkFileName(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, p := range protocol.RolloutPlatforms {
			if len(fileName(p)) == 0 {
				b.Fatal("empty")
			}
		}
	}
}

func BenchmarkOutdated_50Uploads(b *testing.B) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	all := make([]upload, 50)
	for i := range all {
		all[i] = upload{
			id: fmt.Sprintf("%012x-%012x", i, i*31),
			at: base.Add(time.Duration(i) * time.Hour),
		}
	}
	current := all[49].id
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		old := outdated(all, current)
		if len(old) != 47 {
			b.Fatalf("len=%d", len(old))
		}
	}
}

func BenchmarkFormatAndParseResult(b *testing.B) {
	res := Result{
		Outcome: Rolled,
		From:    "0.2.0.11-dev.4",
		Version: "0.2.0.12-dev.5",
		Detail:  "healthy after 30s soak",
	}
	prefix := "Welcome to Ubuntu 24.04 LTS\nLast login: Sat Dec 26 00:40:00 2026 from 10.0.0.1\n"
	b.ReportAllocs()
	for b.Loop() {
		line := FormatResult(res)
		got, err := ParseResult(prefix + line + "\n")
		if err != nil || got != res {
			b.Fatalf("got=%+v err=%v", got, err)
		}
	}
}

func BenchmarkCopyFile_1MB(b *testing.B) {
	dir := b.TempDir()
	src := filepath.Join(dir, "src-bin")
	dst := filepath.Join(dir, "dst-bin")
	payload := bytes.Repeat([]byte("kaji-rollout-binary-payload-0123"), 32*1024) // 1 MiB
	if err := os.WriteFile(src, payload, 0o700); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for b.Loop() {
		if err := copyFile(dst, src, dir); err != nil {
			b.Fatal(err)
		}
	}
}
