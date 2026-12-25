package state

import (
	"crypto/sha256"
	"encoding/hex"
	"hash/maphash"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/elastic/go-freelru"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/office"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Limits of the viewed-file cache (Alma caches viewed files for offline reading): at most viewedFilesMaxCount copies taking viewedFilesMaxBytes, the least recently opened going first; a file over viewedFileMaxBytes is never cached.
const (
	viewedFilesMaxBytes = 100 * 1024 * 1024
	viewedFilesMaxCount = 500
	viewedFileMaxBytes  = 2 * 1024 * 1024
)

// What a viewed-file cache entry holds: a file as the editor read it, or the bytes of an image or an Office document.
const (
	viewedText  = "text"
	viewedImage = "image"
)

// ViewedFile is one cached copy of a file opened on a host: where it came from, the hash and size of what was kept, and when it was fetched. Read is the editor's read of the file without its content, which is kept in Blob beside the other copies.
type ViewedFile struct {
	Kind      string                    `json:"kind"`
	HostID    string                    `json:"hostId"`
	Cwd       string                    `json:"cwd"`
	Path      string                    `json:"path"`
	Hash      string                    `json:"hash"`
	Size      int64                     `json:"size"`
	FetchedAt time.Time                 `json:"fetchedAt"`
	Read      protocol.FileReadResponse `json:"read,omitzero"`
	Blob      string                    `json:"blob"`
}

func viewedFileKey(kind, hostID, cwd, path string) string {
	return kind + "\x00" + hostID + "\x00" + filepath.Clean(cwd) + "\x00" + path
}

// FileCacheState keeps copies of the files opened in the editor and the file viewers on a phone, so they still open while the host is unreachable. The copies live in the app's data directory; their index is kept in storage, least recently opened first. Desktop builds keep none.
type FileCacheState struct {
	app     *AppState
	enabled bool
	dir     string
	index   *core.Persisted[[]ViewedFile]
	// maxBytes and maxFile are viewedFilesMaxBytes and viewedFileMaxBytes outside tests.
	maxBytes, maxFile int64

	// mu guards lru and bytes, which the copies' disk writes update off the UI goroutine.
	mu    sync.Mutex
	lru   *freelru.LRU[string, ViewedFile]
	bytes int64
}

func newFileCacheState(cx *core.Scope, s *AppState, enabled bool) *FileCacheState {
	if !enabled || cx.DataDir() == "" {
		return &FileCacheState{app: s}
	}
	return newFileCacheIn(cx, s, filepath.Join(cx.DataDir(), "viewed-files"), viewedFilesMaxCount, viewedFilesMaxBytes, viewedFileMaxBytes)
}

// newFileCacheIn keeps copies in dir within the given limits.
func newFileCacheIn(cx *core.Scope, s *AppState, dir string, maxCount int, maxBytes, maxFile int64) *FileCacheState {
	c := &FileCacheState{app: s, enabled: true, dir: dir, maxBytes: maxBytes, maxFile: maxFile}
	c.index = core.NewPersisted(cx, "kaji.viewedFiles", []ViewedFile(nil), core.PersistOptions{})
	seed := maphash.MakeSeed()
	lru, err := freelru.New[string, ViewedFile](uint32(maxCount), func(k string) uint32 { return uint32(maphash.String(seed, k)) })
	if err != nil {
		return &FileCacheState{app: s}
	}
	lru.SetOnEvict(func(_ string, v ViewedFile) {
		c.bytes -= v.Size
		_ = os.Remove(filepath.Join(c.dir, v.Blob))
	})
	c.lru = lru
	for _, v := range core.Untracked(cx, c.index.Get) {
		if v.Size <= c.maxFile {
			c.lru.Add(viewedFileKey(v.Kind, v.HostID, v.Cwd, v.Path), v)
			c.bytes += v.Size
		}
	}
	c.trimLocked()
	return c
}

// Enabled reports whether this build keeps viewed files.
func (c *FileCacheState) Enabled() bool { return c.enabled }

// trimLocked evicts the least recently opened copies until the cache fits maxBytes; the count limit is the LRU's capacity.
func (c *FileCacheState) trimLocked() {
	for c.bytes > c.maxBytes {
		if _, _, ok := c.lru.RemoveOldest(); !ok {
			c.bytes = 0
			return
		}
	}
}

// snapshotLocked is the index to store, least recently opened first.
func (c *FileCacheState) snapshotLocked() []ViewedFile {
	keys := c.lru.Keys()
	out := make([]ViewedFile, 0, len(keys))
	for _, k := range keys {
		if v, ok := c.lru.Peek(k); ok {
			out = append(out, v)
		}
	}
	return out
}

// put stores a copy of data under kind's key off the UI goroutine (see store).
func (c *FileCacheState) put(kind, hostID, cwd, path string, size int64, read protocol.FileReadResponse, data []byte) {
	if !c.enabled || hostID == "" || path == "" {
		return
	}
	fetched := c.app.Scope.WallTime()
	go c.store(kind, hostID, cwd, path, size, read, data, fetched)
}

// store keeps data as the copy under kind's key and makes it the most recently opened. A file over maxFile, or an image without bytes, drops any older copy instead.
func (c *FileCacheState) store(kind, hostID, cwd, path string, size int64, read protocol.FileReadResponse, data []byte, fetched time.Time) {
	key := viewedFileKey(kind, hostID, cwd, path)
	c.mu.Lock()
	defer c.mu.Unlock()
	if size > c.maxFile || int64(len(data)) > c.maxFile || kind == viewedImage && len(data) == 0 {
		if c.lru.Remove(key) {
			c.persistLocked()
		}
		return
	}
	sum := sha256.Sum256(data)
	name := sha256.Sum256([]byte(key))
	v := ViewedFile{
		Kind:      kind,
		HostID:    hostID,
		Cwd:       filepath.Clean(cwd),
		Path:      path,
		Hash:      hex.EncodeToString(sum[:]),
		Size:      int64(len(data)),
		FetchedAt: fetched,
		Blob:      hex.EncodeToString(name[:]),
	}
	if kind == viewedText {
		read.Content = ""
		v.Read = read
	}
	if old, ok := c.lru.Peek(key); ok && old.Hash == v.Hash {
		// Same content: refresh its place and time without writing it again.
		c.lru.Add(key, v)
		c.persistLocked()
		return
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(c.dir, v.Blob), data, 0o600); err != nil {
		return
	}
	if old, ok := c.lru.Peek(key); ok {
		c.bytes -= old.Size
	}
	c.lru.Add(key, v)
	c.bytes += v.Size
	c.trimLocked()
	c.persistLocked()
}

func (c *FileCacheState) persistLocked() {
	snap := c.snapshotLocked()
	c.app.Scope.Post(func() { _ = c.index.Set(snap) })
}

// PutRead keeps the editor's read of a file.
func (c *FileCacheState) PutRead(hostID, cwd string, res protocol.FileReadResponse) {
	// An image's or a binary file's read has no content, only what the editor shows about it; its size still decides whether it is kept.
	c.put(viewedText, hostID, cwd, res.Path, res.Size, res, []byte(res.Content))
}

// PutImage keeps the bytes of an image or an Office document for its preview.
func (c *FileCacheState) PutImage(hostID, cwd, path string, data []byte) {
	c.put(viewedImage, hostID, cwd, path, int64(len(data)), protocol.FileReadResponse{}, data)
}

// lookup reads a cached copy and marks it the most recently opened. It reads the disk, so it runs off the UI goroutine.
func (c *FileCacheState) lookup(kind, hostID, cwd, path string) (ViewedFile, []byte, bool) {
	if !c.enabled {
		return ViewedFile{}, nil, false
	}
	key := viewedFileKey(kind, hostID, cwd, path)
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.lru.Get(key)
	if !ok {
		return ViewedFile{}, nil, false
	}
	data, err := os.ReadFile(filepath.Join(c.dir, v.Blob))
	if err != nil {
		c.lru.Remove(key)
		c.persistLocked()
		return ViewedFile{}, nil, false
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != v.Hash {
		c.lru.Remove(key)
		c.persistLocked()
		return ViewedFile{}, nil, false
	}
	c.persistLocked()
	return v, data, true
}

// Offline returns the cached copy of a file as the editor opens it: its read with the content, the bytes of an image or an Office document, and when it was fetched. It reads the disk, so it runs off the UI goroutine.
func (c *FileCacheState) Offline(hostID, cwd, path string) (protocol.FileReadResponse, []byte, time.Time, bool) {
	v, data, ok := c.lookup(viewedText, hostID, cwd, path)
	if !ok {
		return protocol.FileReadResponse{}, nil, time.Time{}, false
	}
	res := v.Read
	res.Content = string(data)
	var img []byte
	if isImagePath(path) || office.KindOf(path) != "" {
		if iv, idata, ok := c.lookup(viewedImage, hostID, cwd, path); ok {
			img = idata
			if iv.FetchedAt.Before(v.FetchedAt) {
				v.FetchedAt = iv.FetchedAt
			}
		}
	}
	return res, img, v.FetchedAt, true
}
