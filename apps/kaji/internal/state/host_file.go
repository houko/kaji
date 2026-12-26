package state

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"math"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Media kinds of a file that is shown without its text.
const (
	MediaPDF     = "pdf"
	MediaVideo   = "video"
	MediaAudio   = "audio"
	MediaArchive = "archive"
)

// MediaKind returns how a file that is no text is shown: as a PDF, a video, a sound or the list of what an archive holds, or "" for none of these.
func MediaKind(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf":
		return MediaPDF
	case ".mp4", ".m4v", ".mov", ".webm", ".mkv", ".avi", ".ogv", ".3gp":
		return MediaVideo
	case ".mp3", ".m4a", ".aac", ".wav", ".flac", ".ogg", ".oga", ".opus", ".aif", ".aiff":
		return MediaAudio
	case ".zip", ".jar", ".war", ".apk", ".aab", ".ipa", ".whl", ".nupkg", ".vsix", ".xpi", ".epub":
		return MediaArchive
	}
	return ""
}

const (
	hostFileBlock = 512 << 10
	// hostFileKept is how many blocks of a file stay in memory: enough for a player that reads the index at the end of a video next to its picture and its sound.
	hostFileKept = 24
)

var (
	// ErrHostFileUnsupported is OpenHostFile's error for a file that is too large to be read whole on a host whose Kaji cannot send parts.
	ErrHostFileUnsupported = errors.New("the host's Kaji is too old to show a file of this size")
	errHostFileChanged     = errors.New("the file changed while it was being read")
	errHostFileClosed      = errors.New("the file is closed")
)

// HostFile reads a file of a workspace from its host in parts, as they are needed, and keeps only the last ones.
type HostFile struct {
	size  int64
	fetch func(ctx context.Context, offset, length int64) (data []byte, size int64, err error)

	ctx   context.Context
	close context.CancelFunc

	mu     sync.Mutex
	blocks map[int64]*hostBlock
	recent []int64 // the blocks' numbers, the last used at the end
}

type hostBlock struct {
	done chan struct{}
	data []byte
	err  error
}

// OpenHostFile opens the file of size bytes at rel in the workspace cwd of cl's host. A host that cannot send parts sends a small file whole, and a large one is refused.
func OpenHostFile(cl *client.Client, cwd, rel string, size int64) (*HostFile, error) {
	if cl.ServerInfo().Features.FileRanges {
		return newHostFile(size, func(ctx context.Context, offset, length int64) ([]byte, int64, error) {
			// Long enough for one block over a slow link.
			ctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			return cl.DownloadFileRange(ctx, cwd, rel, offset, length)
		}), nil
	}
	if size > protocol.MaxFileDownloadBytes {
		return nil, ErrHostFileUnsupported
	}
	var mu sync.Mutex
	var whole []byte
	return newHostFile(size, func(ctx context.Context, offset, length int64) ([]byte, int64, error) {
		mu.Lock()
		defer mu.Unlock()
		if whole == nil {
			// As SaveFileHere waits for a file of this size.
			ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()
			data, err := cl.DownloadFile(ctx, cwd, rel)
			if err != nil {
				return nil, 0, err
			}
			whole = data
		}
		n := int64(len(whole))
		return whole[min(offset, n):min(offset+length, n)], n, nil
	}), nil
}

func newHostFile(size int64, fetch func(ctx context.Context, offset, length int64) ([]byte, int64, error)) *HostFile {
	ctx, cancel := context.WithCancel(context.Background())
	return &HostFile{size: size, fetch: fetch, ctx: ctx, close: cancel, blocks: map[int64]*hostBlock{}}
}

// Size is the size of the file.
func (f *HostFile) Size() int64 { return f.size }

// Close ends the reads under way and those to come.
func (f *HostFile) Close() { f.close() }

// Reader returns a reader of the whole file whose reads end with ctx.
func (f *HostFile) Reader(ctx context.Context) io.ReadSeekCloser {
	return hostFileReader{io.NewSectionReader(f.At(ctx), 0, f.size)}
}

type hostFileReader struct{ *io.SectionReader }

func (hostFileReader) Close() error { return nil }

// At returns the file for reads at any place that end with ctx.
func (f *HostFile) At(ctx context.Context) io.ReaderAt { return hostFileAt{f, ctx} }

type hostFileAt struct {
	f   *HostFile
	ctx context.Context
}

func (a hostFileAt) ReadAt(p []byte, off int64) (n int, err error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	for n < len(p) {
		at := off + int64(n)
		if at >= a.f.size {
			return n, io.EOF
		}
		data, err := a.f.block(a.ctx, at/hostFileBlock)
		if err != nil {
			return n, err
		}
		n += copy(p[n:], data[at%hostFileBlock:])
	}
	return n, nil
}

// block returns block i, waiting for it, and has the one after it fetched too, as most readers go on to it.
func (f *HostFile) block(ctx context.Context, i int64) ([]byte, error) {
	f.mu.Lock()
	b := f.start(i)
	if (i+1)*hostFileBlock < f.size && f.blocks[i+1] == nil {
		f.start(i + 1)
		f.used(i)
	}
	f.mu.Unlock()
	select {
	case <-b.done:
		return b.data, b.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.ctx.Done():
		return nil, errHostFileClosed
	}
}

// start returns block i, fetching it unless it is there or on its way. f.mu is held.
func (f *HostFile) start(i int64) *hostBlock {
	b := f.blocks[i]
	if b == nil {
		b = &hostBlock{done: make(chan struct{})}
		f.blocks[i] = b
		go f.load(i, b)
	}
	f.used(i)
	for len(f.recent) > hostFileKept {
		delete(f.blocks, f.recent[0])
		f.recent = f.recent[1:]
	}
	return b
}

// used makes block i the last one used. f.mu is held.
func (f *HostFile) used(i int64) {
	for at, n := range f.recent {
		if n == i {
			f.recent = append(f.recent[:at], f.recent[at+1:]...)
			break
		}
	}
	f.recent = append(f.recent, i)
}

func (f *HostFile) load(i int64, b *hostBlock) {
	defer close(b.done)
	off := i * hostFileBlock
	want := min(hostFileBlock, f.size-off)
	data, size, err := f.fetch(f.ctx, off, want)
	if err == nil && (size != f.size || int64(len(data)) != want) {
		err = errHostFileChanged
	}
	if err == nil {
		b.data = data
		return
	}
	b.err = err
	// The next read tries again.
	f.mu.Lock()
	if f.blocks[i] == b {
		delete(f.blocks, i)
		for at, n := range f.recent {
			if n == i {
				f.recent = append(f.recent[:at], f.recent[at+1:]...)
				break
			}
		}
	}
	f.mu.Unlock()
}

// ArchiveEntry is one file or folder a zip archive holds.
type ArchiveEntry struct {
	Name string // slash-separated path in the archive
	Dir  bool
	Size uint64 // unpacked, as the archive says
}

// Archive is what a zip archive says it holds.
type Archive struct {
	Entries []ArchiveEntry
	Files   int
	Size    uint64 // of all files, unpacked
}

// archiveReadLimit bounds what ListArchive reads. An archive's directory takes about a hundred bytes for each file, so this is enough for some tens of thousands.
const archiveReadLimit = 4 << 20

// ErrArchiveTooLong is ListArchive's error for an archive of more files than it lists.
var ErrArchiveTooLong = errors.New("the archive holds too many files to list")

// ListArchive reads what the zip archive f holds from its directory. It unpacks nothing.
func ListArchive(ctx context.Context, f *HostFile) (Archive, error) {
	r := &limitedReaderAt{r: f.At(ctx), left: archiveReadLimit}
	z, err := zip.NewReader(r, f.size)
	if r.over {
		return Archive{}, ErrArchiveTooLong
	}
	// Names that lead out of the archive matter only to someone who unpacks it.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return Archive{}, err
	}
	a := Archive{Entries: make([]ArchiveEntry, 0, len(z.File))}
	for _, file := range z.File {
		e := ArchiveEntry{Name: strings.ToValidUTF8(strings.TrimSuffix(file.Name, "/"), "�"), Dir: strings.HasSuffix(file.Name, "/")}
		if !e.Dir {
			e.Size = file.UncompressedSize64
			a.Files++
			if a.Size += e.Size; a.Size < e.Size {
				a.Size = math.MaxUint64
			}
		}
		a.Entries = append(a.Entries, e)
	}
	return a, nil
}

type limitedReaderAt struct {
	r    io.ReaderAt
	left int
	over bool
}

func (l *limitedReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if l.left -= len(p); l.left < 0 {
		l.over = true
		return 0, ErrArchiveTooLong
	}
	return l.r.ReadAt(p, off)
}
