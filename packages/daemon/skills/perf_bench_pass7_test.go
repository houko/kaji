//go:build !js

package skills

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkVisibleClean32KB(b *testing.B) {
	text := strings.Repeat("# Skill instructions\nRun `go test ./...` and report any failures cleanly.\r\n\t- check edge cases\n", 320)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if got := visible(text); len(got) != len(text) {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkVisibleWithHidden(b *testing.B) {
	text := strings.Repeat("Run step\u200b carefully \x1b[8mhidden\U000E0041 line\r\n", 128)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if got := visible(text); len(got) <= len(text) {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkFoldPathASCII(b *testing.B) {
	paths := []string{
		"skills/tables/scripts/fill.sh",
		"skills/Tables/Scripts/Fill.SH",
		"SKILL.md",
		"docs/reference/guide.md",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		_ = foldPath(paths[i%len(paths)])
	}
}

func BenchmarkReviewRepository20Skills(b *testing.B) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	addFile := func(name string, mode fs.FileMode, data []byte) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			b.Fatal(err)
		}
	}
	body := strings.Repeat("Use this skill to inspect logs and summarize findings.\n", 80)
	for i := range 20 {
		dir := fmt.Sprintf("skills/skill-%02d", i)
		addFile(dir+"/SKILL.md", 0o644, []byte(fmt.Sprintf("---\nname: skill-%02d\ndescription: Helper skill %02d\n---\n%s", i, i, body)))
		addFile(dir+"/scripts/run.sh", 0o755, []byte("#!/bin/sh\necho ok\n"))
		addFile(dir+"/README.md", 0o644, []byte("# Readme\nDetails.\n"))
	}
	if err := zw.Close(); err != nil {
		b.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		b.Fatal(err)
	}
	snap := git.Snapshot{
		Commit:      strings.Repeat("a", 40),
		CommittedAt: time.Now().UTC(),
		Files:       zr,
	}
	home := b.TempDir()
	roots := DefaultInstallDirs(home)
	m := newManager(b.TempDir(), BundleFS(), func() ([]string, error) { return roots, nil })
	m.Snapshot = func(context.Context, string, string) (git.Snapshot, error) { return snap, nil }
	ctx := context.Background()
	req := protocol.RepositorySkillReviewRequest{Source: "acme/office"}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rev, err := m.ReviewRepository(ctx, req)
		if err != nil || len(rev.Skills) != 20 {
			b.Fatalf("skills=%d err=%v", len(rev.Skills), err)
		}
	}
}
