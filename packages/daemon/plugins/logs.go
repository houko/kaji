//go:build !js

package plugins

import (
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxLogEntries bounds each plugin's in-memory output tail. Daemon restarts do not retain it; removing the plugin clears it.
const maxLogEntries = 500

// maxLogLineBytes truncates a single runaway line so one write cannot evict the whole tail.
const maxLogLineBytes = 4096

type logRing struct {
	mu      sync.Mutex
	entries []protocol.PluginLogEntry
	start   int
}

func (r *logRing) add(stream, text string) {
	end := len(text)
	for end > 0 && (text[end-1] == '\n' || text[end-1] == '\r') {
		end--
	}
	text = text[:end]
	if len(text) > maxLogLineBytes {
		text = text[:maxLogLineBytes] + "…"
	}
	e := protocol.PluginLogEntry{Time: time.Now().UTC(), Stream: stream, Text: text}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.entries) < maxLogEntries {
		if r.entries == nil {
			r.entries = make([]protocol.PluginLogEntry, 0, 16)
		}
		r.entries = append(r.entries, e)
		return
	}
	r.entries[r.start] = e
	r.start = (r.start + 1) % maxLogEntries
}

// tail returns the newest limit entries in chronological order (all when limit <= 0).
func (r *logRing) tail(limit int) []protocol.PluginLogEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.entries)
	out := make([]protocol.PluginLogEntry, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, r.entries[(r.start+i)%n])
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// lineWriter splits a byte stream into log lines.
type lineWriter struct {
	mu     sync.Mutex
	buf    []byte
	stream string
	ring   *logRing
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		idx := -1
		for i, b := range w.buf {
			if b == '\n' {
				idx = i
				break
			}
		}
		if idx < 0 {
			if len(w.buf) > maxLogLineBytes {
				w.ring.add(w.stream, string(w.buf))
				w.buf = w.buf[:0]
			}
			return len(p), nil
		}
		w.ring.add(w.stream, string(w.buf[:idx]))
		w.buf = w.buf[idx+1:]
	}
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.ring.add(w.stream, string(w.buf))
		w.buf = w.buf[:0]
	}
}
