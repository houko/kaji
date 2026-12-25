//go:build !js

package config

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// DaemonLogName is the daemon log file inside $KAJI_HOME, shared by the daemon's structured logger and the stdout/stderr of a detached `kaji daemon start`.
const DaemonLogName = "daemon.log"

// DaemonLogMaxBytes is the size at which daemon.log rotates to daemon.log.1 (one backup is kept).
const DaemonLogMaxBytes int64 = 10 * 1024 * 1024

// LogPath returns $KAJI_HOME/daemon.log.
func (m *Manager) LogPath() string { return filepath.Join(m.homeDir, DaemonLogName) }

// RotateLogIfLarge renames path to path.1 when it is at least maxBytes, replacing an older backup.
func RotateLogIfLarge(path string, maxBytes int64) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() < maxBytes {
		return nil
	}
	_ = os.Remove(path + ".1")
	return os.Rename(path, path+".1")
}

// LogFile is an append-only daemon log that rotates itself once it grows past its size limit.
type LogFile struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	f        *os.File
	size     int64
}

// OpenLogFile opens (creating if needed) an appending log at path, rotating it first when it is already over maxBytes.
func OpenLogFile(path string, maxBytes int64) (*LogFile, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := RotateLogIfLarge(path, maxBytes); err != nil {
		return nil, err
	}
	l := &LogFile{path: path, maxBytes: maxBytes}
	if err := l.openLocked(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *LogFile) openLocked() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	l.f = f
	l.size = info.Size()
	return nil
}

// Write appends p, rotating the file first when p would push it past the size limit.
func (l *LogFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return 0, os.ErrClosed
	}
	if l.size > 0 && l.size+int64(len(p)) > l.maxBytes {
		_ = l.f.Close()
		l.f = nil
		if err := RotateLogIfLarge(l.path, 0); err != nil {
			return 0, err
		}
		if err := l.openLocked(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// Close closes the underlying file.
func (l *LogFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

var tailBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 32*1024)
		return &b
	},
}

// TailFile returns up to lines trailing non-empty lines of path, reading at most maxBytes from its end. A missing file yields no lines.
func TailFile(path string, lines int, maxBytes int64) ([]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size == 0 {
		return nil, nil
	}
	start := size - maxBytes
	if start < 0 {
		start = 0
	}
	if lines > 0 {
		// Read from the end in progressively larger chunks up to maxBytes so tailing
		// a large log file only reads the trailing kilobytes needed.
		const initialChunk int64 = 32 * 1024
		window := min(size-start, max(initialChunk, int64(lines)*256))
		bp := tailBufPool.Get().(*[]byte)
		defer func() {
			if cap(*bp) <= 256*1024 {
				tailBufPool.Put(bp)
			}
		}()
		for {
			readStart := size - window
			if readStart < start {
				readStart = start
			}
			need := int(size - readStart)
			if cap(*bp) < need {
				*bp = make([]byte, need)
			}
			buf := (*bp)[:need]
			n, rerr := f.ReadAt(buf, readStart)
			if rerr != nil && !errors.Is(rerr, io.EOF) {
				return nil, rerr
			}
			buf = buf[:n]
			data := buf
			if readStart > 0 {
				// Drop the partial first line cut by the byte window.
				if i := bytes.IndexByte(data, '\n'); i >= 0 {
					data = data[i+1:]
				} else if readStart > start {
					window *= 4
					continue
				} else {
					data = nil
				}
			}
			out := tailLinesFromBuf(data, lines)
			if len(out) >= lines || readStart == start {
				return out, nil
			}
			window *= 4
		}
	}
	buf := make([]byte, size-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	buf = buf[:n]
	if start > 0 {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	var out []string
	rest := buf
	for len(rest) > 0 {
		var line []byte
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = nil
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		out = append(out, string(line))
	}
	return out, nil
}

func tailLinesFromBuf(buf []byte, lines int) []string {
	type span struct{ start, end int }
	var spansBuf [128]span
	var spans []span
	if lines <= len(spansBuf) {
		spans = spansBuf[:0]
	} else {
		spans = make([]span, 0, lines)
	}
	end := len(buf)
	for end > 0 && len(spans) < lines {
		nl := bytes.LastIndexByte(buf[:end], '\n')
		lStart := 0
		if nl >= 0 {
			lStart = nl + 1
		}
		lEnd := end
		if nl >= 0 {
			end = nl
		} else {
			end = 0
		}
		if len(bytes.TrimSpace(buf[lStart:lEnd])) == 0 {
			continue
		}
		spans = append(spans, span{start: lStart, end: lEnd})
	}
	if len(spans) == 0 {
		return nil
	}
	// Copy the contiguous tail slice into one backing string so all returned line strings share 1 allocation.
	lo := spans[len(spans)-1].start
	hi := spans[0].end
	packed := string(buf[lo:hi])
	out := make([]string, len(spans))
	for i := range spans {
		sp := spans[len(spans)-1-i]
		out[i] = packed[sp.start-lo : sp.end-lo]
	}
	return out
}
