//go:build !js

package state

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// servedFile answers a HostFile's reads from data and keeps what it was asked for.
type servedFile struct {
	mu     sync.Mutex
	data   []byte
	fail   error
	asked  int64
	starts map[int64]int
}

func (s *servedFile) open(t *testing.T) *HostFile {
	s.starts = map[int64]int{}
	f := newHostFile(int64(len(s.data)), func(_ context.Context, offset, length int64) ([]byte, int64, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.asked += length
		s.starts[offset]++
		if s.fail != nil {
			return nil, 0, s.fail
		}
		return s.data[offset : offset+length], int64(len(s.data)), nil
	})
	t.Cleanup(f.Close)
	return f
}

func (s *servedFile) bytesAsked() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

func (s *servedFile) fetches(offset int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starts[offset]
}

func TestHostFileReadsInParts(t *testing.T) {
	data := make([]byte, 40*hostFileBlock+123)
	for i := range data {
		data[i] = byte(i * 7 % 251)
	}
	served := &servedFile{data: data}
	f := served.open(t)
	end := make([]byte, 100)
	if _, err := f.At(t.Context()).ReadAt(end, f.Size()-100); err != nil || !bytes.Equal(end, data[len(data)-100:]) {
		t.Fatalf("the end of the file: %v", err)
	}
	if asked := served.bytesAsked(); asked > 2*hostFileBlock {
		t.Fatalf("the last 100 bytes took %d", asked)
	}
	r := f.Reader(t.Context())
	got, err := io.ReadAll(iotest.HalfReader(r))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %d bytes of %d: %v", len(got), len(data), err)
	}
	f.mu.Lock()
	kept, order := len(f.blocks), len(f.recent)
	f.mu.Unlock()
	if kept > hostFileKept || kept != order {
		t.Fatalf("%d parts stay in memory, %d of them in order", kept, order)
	}
	// A part that is still there is not fetched again.
	before := served.fetches(40 * hostFileBlock)
	if _, err := f.At(t.Context()).ReadAt(end, f.Size()-100); err != nil || served.fetches(40*hostFileBlock) != before {
		t.Fatalf("the last part was fetched again: %v", err)
	}
	if n, err := f.At(t.Context()).ReadAt(end, f.Size()-10); n != 10 || err != io.EOF {
		t.Fatalf("reading past the end gives %d bytes, %v", n, err)
	}
}

func TestHostFileErrors(t *testing.T) {
	served := &servedFile{data: make([]byte, 1000), fail: errors.New("the line is down")}
	f := served.open(t)
	p := make([]byte, 10)
	if _, err := f.At(t.Context()).ReadAt(p, 0); err == nil {
		t.Fatal("a failed read gave data")
	}
	served.mu.Lock()
	served.fail = nil
	served.mu.Unlock()
	if _, err := f.At(t.Context()).ReadAt(p, 0); err != nil {
		t.Fatalf("a read after the failure: %v", err)
	}

	grown := newHostFile(1000, func(context.Context, int64, int64) ([]byte, int64, error) { return make([]byte, 1000), 1200, nil })
	defer grown.Close()
	if _, err := grown.At(t.Context()).ReadAt(p, 0); !errors.Is(err, errHostFileChanged) {
		t.Fatalf("a file that grew reads with %v", err)
	}

	stuck := newHostFile(1000, func(ctx context.Context, _, _ int64) ([]byte, int64, error) {
		<-ctx.Done()
		return nil, 0, ctx.Err()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := stuck.At(ctx).ReadAt(p, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a read whose player left ends with %v", err)
	}
	time.AfterFunc(20*time.Millisecond, stuck.Close)
	if _, err := stuck.At(t.Context()).ReadAt(p, 0); err == nil {
		t.Fatal("a read of a closed file gave data")
	}
}

// TestHostFileOfAnOldHost reads a small file whole from a host that cannot send parts, and refuses a large one.
func TestHostFileOfAnOldHost(t *testing.T) {
	cl := client.New(client.Options{URL: "ws://127.0.0.1:1"}, client.EventHandlers{})
	if _, err := OpenHostFile(cl, "/tmp", "film.mov", protocol.MaxFileDownloadBytes+1); !errors.Is(err, ErrHostFileUnsupported) {
		t.Fatalf("a large file opens with %v", err)
	}
	f, err := OpenHostFile(cl, "/tmp", "clip.mov", protocol.MaxFileDownloadBytes)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func zipOf(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range names {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(name, "/") {
			if _, err := io.WriteString(f, strings.Repeat("x", len(name))); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestListArchive(t *testing.T) {
	list := func(data []byte) (Archive, int64, error) {
		served := &servedFile{data: data}
		a, err := ListArchive(t.Context(), served.open(t))
		return a, served.bytesAsked(), err
	}
	a, _, err := list(zipOf(t, "docs/", "docs/guide.md", "../outside.txt", "caf\xe9.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := []ArchiveEntry{{Name: "docs", Dir: true}, {Name: "docs/guide.md", Size: 13}, {Name: "../outside.txt", Size: 14}, {Name: "caf\uFFFD.txt", Size: 8}}
	if fmt.Sprint(a.Entries) != fmt.Sprint(want) || a.Files != 3 || a.Size != 35 {
		t.Fatalf("the archive lists %+v", a)
	}
	if a, _, err := list(zipOf(t)); err != nil || len(a.Entries) != 0 {
		t.Fatalf("an empty archive lists %v, %v", a, err)
	}
	if _, _, err := list([]byte("PK\x03\x04 cut off")); err == nil || errors.Is(err, ErrArchiveTooLong) {
		t.Fatalf("a damaged archive lists with %v", err)
	}

	names := make([]string, 60_000)
	for i := range names {
		names[i] = fmt.Sprintf("node_modules/package-%05d/lib/index.js", i)
	}
	data := zipOf(t, names...)
	_, asked, err := list(data)
	if !errors.Is(err, ErrArchiveTooLong) {
		t.Fatalf("an archive of 60,000 files lists with %v", err)
	}
	if asked > 2*archiveReadLimit {
		t.Fatalf("refusing it took %d bytes", asked)
	}
}

func TestMediaKind(t *testing.T) {
	for name, want := range map[string]string{
		"guide.PDF": MediaPDF, "docs/clip.mov": MediaVideo, "voice.m4a": MediaAudio, "build.zip": MediaArchive, "app.jar": MediaArchive,
		"budget.xlsx": "", "main.go": "", "pdf": "", "src.tar.gz": "",
	} {
		if got := MediaKind(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}
