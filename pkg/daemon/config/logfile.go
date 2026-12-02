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
	start := info.Size() - maxBytes
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	buf, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if start > 0 {
		// Drop the partial first line cut by the byte window.
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	var out []string
	for _, line := range bytes.Split(buf, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		out = append(out, string(line))
	}
	if lines > 0 && len(out) > lines {
		out = out[len(out)-lines:]
	}
	return out, nil
}
