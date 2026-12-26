//go:build !js && !ios && !android

package devrelease

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkHash(b *testing.B) {
	data := bytes.Repeat([]byte("manifest-bytes-0123456789abcdef"), 16)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		_ = Hash(data)
	}
}

func BenchmarkDigest4MiB(b *testing.B) {
	path := filepath.Join(b.TempDir(), "kaji-cli")
	payload := bytes.Repeat([]byte("0123456789abcdef"), 256*1024) // 4 MiB
	if err := os.WriteFile(path, payload, 0o700); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for b.Loop() {
		if _, err := Digest(path); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPublishDaemon4MiB(b *testing.B) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 256*1024) // 4 MiB
	sum := Hash(payload)
	rev := strings.Repeat("a", 40)

	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		root := b.TempDir()
		st := Store{Root: root}
		out := filepath.Join(root, "stage")
		if err := os.MkdirAll(out, 0o700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(Binary(out, "kaji-cli"), payload, 0o700); err != nil {
			b.Fatal(err)
		}
		m := Manifest{
			Component:      ComponentServer,
			Revision:       rev,
			Source:         "github.com/yldm-ai/kaji",
			Platform:       runtime.GOOS + "/" + runtime.GOARCH,
			Server:         sum,
			Channel:        "development",
			Protocol:       protocol.ProtocolVersion,
			MinProtocol:    protocol.MinProtocolVersion,
			StudioRevision: protocol.StudioProtocolRevision,
		}
		b.StartTimer()
		if _, err := st.Publish(out, m); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPruneVersionsNoOp(b *testing.B) {
	home := b.TempDir()
	fresh := filepath.Join(home, "daemon-builds", "downloads", "v0.1.0.9")
	if err := os.MkdirAll(fresh, 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(Binary(fresh, "kaji-cli"), []byte("cli"), 0o700); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		removed, err := PruneVersions(context.Background(), home, "0.1.0.9", false)
		if err != nil || len(removed) != 0 {
			b.Fatalf("removed=%v err=%v", removed, err)
		}
	}
}

func BenchmarkPruneVersionsWithOldDirs(b *testing.B) {
	old := time.Now().Add(-48 * time.Hour)
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		home := b.TempDir()
		dir := filepath.Join(home, "daemon-builds", "downloads", "v0.1.0.1")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			b.Fatal(err)
		}
		bin := Binary(dir, "kaji-cli")
		if err := os.WriteFile(bin, []byte("cli"), 0o700); err != nil {
			b.Fatal(err)
		}
		_ = os.Chtimes(bin, old, old)
		_ = os.Chtimes(dir, old, old)
		b.StartTimer()
		removed, err := PruneVersions(context.Background(), home, "0.1.0.9", false)
		if err != nil || len(removed) != 1 {
			b.Fatalf("removed=%v err=%v", removed, err)
		}
	}
}

func BenchmarkIdleSessions(b *testing.B) {
	sessions := make([]protocol.SessionSnapshot, 64)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:     "ag-" + string(rune('a'+(i%26))) + string(rune('0'+(i%10))),
			Status: protocol.SessionStatusIdle,
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := IdleSessions(sessions); err != nil {
			b.Fatal(err)
		}
	}
}
