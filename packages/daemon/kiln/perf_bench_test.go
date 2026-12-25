//go:build !js

package kiln

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkKiln_BuildCommand(b *testing.B) {
	paths := []string{
		"/Users/dev/project/assets/hero.scene.yaml",
		"/Users/dev/project/assets/bracket.cad.yaml",
		"/Users/dev/project/assets/statue.sculpt.yaml",
		"/Users/dev/project/assets/robot.assembly.yaml",
		"/Users/dev/project/assets/output/MODEL.GLB",
		"/Users/dev/project/assets/notes.txt",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, p := range paths {
			_ = buildCommand(p)
		}
	}
}

func BenchmarkKiln_ReadModel_512KB(b *testing.B) {
	p := filepath.Join(b.TempDir(), "model.glb")
	if err := os.WriteFile(p, bytes.Repeat([]byte("glTF"), 128*1024), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		data, err := ReadModel(p)
		if err != nil || len(data) != 512*1024 {
			b.Fatalf("len=%d err=%v", len(data), err)
		}
	}
}

func BenchmarkKiln_ReadModelChunk_64KB(b *testing.B) {
	p := filepath.Join(b.TempDir(), "model.glb")
	if err := os.WriteFile(p, bytes.Repeat([]byte("glTF"), 128*1024), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		chunk, total, eof, err := ReadModelChunk(p, 128*1024, 64*1024)
		if err != nil || len(chunk) != 64*1024 || total != 512*1024 || eof {
			b.Fatalf("len=%d total=%d eof=%v err=%v", len(chunk), total, eof, err)
		}
	}
}

func TestReadModelAndChunkEdgeCases(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.glb")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := ReadModel(empty)
	if err != nil || len(data) != 0 {
		t.Fatalf("empty ReadModel = %d, %v", len(data), err)
	}
	sample := filepath.Join(dir, "sample.glb")
	payload := bytes.Repeat([]byte("0123456789abcdef"), 100)
	if err := os.WriteFile(sample, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadModel(sample)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("ReadModel mismatch: len=%d err=%v", len(got), err)
	}
	var assembled []byte
	for off := int64(0); ; {
		chunk, total, eof, err := ReadModelChunk(sample, off, 300)
		if err != nil || total != int64(len(payload)) {
			t.Fatalf("chunk at %d: total=%d err=%v", off, total, err)
		}
		assembled = append(assembled, chunk...)
		off += int64(len(chunk))
		if eof {
			break
		}
	}
	if !bytes.Equal(assembled, payload) {
		t.Fatal("chunked assembly mismatch")
	}
}
