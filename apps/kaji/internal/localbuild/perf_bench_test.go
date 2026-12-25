//go:build !js && !ios && !android

package localbuild

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkCheckBase4MiB(b *testing.B) {
	home := b.TempDir()
	m, err := Open(home)
	if err != nil {
		b.Fatal(err)
	}
	base := filepath.Join(b.TempDir(), "kaji")
	payload := bytes.Repeat([]byte("desktop-binary-0"), 256*1024) // 4 MiB
	if err := os.WriteFile(base, payload, 0o700); err != nil {
		b.Fatal(err)
	}
	sel := Selection{Base: base, BaseHash: devrelease.Hash(payload)}
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for b.Loop() {
		if _, err := m.check(sel, Target{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheckRelease4MiB(b *testing.B) {
	home := b.TempDir()
	m, err := Open(home)
	if err != nil {
		b.Fatal(err)
	}
	stage := b.TempDir()
	payload := bytes.Repeat([]byte("desktop-binary-0"), 256*1024) // 4 MiB
	sum := devrelease.Hash(payload)
	if err := os.WriteFile(devrelease.Binary(stage, "kaji"), payload, 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(devrelease.Binary(stage, "kaji-cli"), payload, 0o700); err != nil {
		b.Fatal(err)
	}
	rev := strings.Repeat("b", 40)
	id, err := m.Publish(stage, devrelease.Manifest{
		Component:      devrelease.ComponentFull,
		Revision:       rev,
		Source:         "github.com/yldm-ai/kaji",
		Platform:       runtime.GOOS + "/" + runtime.GOARCH,
		App:            sum,
		Server:         sum,
		Channel:        "development",
		Protocol:       protocol.ProtocolVersion,
		MinProtocol:    protocol.MinProtocolVersion,
		StudioRevision: protocol.StudioProtocolRevision,
	})
	if err != nil {
		b.Fatal(err)
	}
	t := Target{ID: id, Revision: rev}
	b.ReportAllocs()
	b.SetBytes(int64(len(payload) * 2))
	b.ResetTimer()
	for b.Loop() {
		if _, err := m.check(Selection{}, t); err != nil {
			b.Fatal(err)
		}
	}
}
