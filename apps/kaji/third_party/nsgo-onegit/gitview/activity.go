package gitview

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// maxActivityEntries caps the bounded in-memory Git activity log.
const maxActivityEntries = 100

// ActivityStatus reports the lifecycle state of a recorded Git operation.
type ActivityStatus int

const (
	ActivityRunning ActivityStatus = iota
	ActivityOK
	ActivityError
	ActivityCancelled
)

// ActivityEntry describes one recorded Git write, sync or long operation.
type ActivityEntry struct {
	ID        uint64
	Op        string
	Summary   string
	RepoPath  string
	StartTime time.Time
	Duration  time.Duration
	Status    ActivityStatus
	Output    string
	Err       string
	cancel    context.CancelFunc
}

// ActivityLog is a thread-safe bounded log of recent and active Git operations.
type ActivityLog struct {
	mu      sync.Mutex
	next    uint64
	limit   int
	entries []ActivityEntry
}

// NewActivityLog creates a bounded ActivityLog keeping up to limit entries.
func NewActivityLog(limit int) *ActivityLog {
	if limit <= 0 {
		limit = maxActivityEntries
	}
	return &ActivityLog{limit: limit}
}

// Start records a running operation and returns its unique ID.
func (l *ActivityLog) Start(op, summary, repoPath string, cancel context.CancelFunc) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	id := l.next
	entry := ActivityEntry{
		ID:        id,
		Op:        op,
		Summary:   summary,
		RepoPath:  repoPath,
		StartTime: time.Now(),
		Status:    ActivityRunning,
		cancel:    cancel,
	}
	l.entries = append(l.entries, entry)
	if len(l.entries) > l.limit {
		l.entries = l.entries[len(l.entries)-l.limit:]
	}
	return id
}

// AppendOutput appends captured command output to entry id.
func (l *ActivityLog) AppendOutput(id uint64, text string) {
	if text == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.entries) - 1; i >= 0; i-- {
		if l.entries[i].ID == id {
			if l.entries[i].Output != "" && !strings.HasSuffix(l.entries[i].Output, "\n") {
				l.entries[i].Output += "\n"
			}
			l.entries[i].Output += text
			return
		}
	}
}

// Finish completes entry id with status, duration, and optional error text.
func (l *ActivityLog) Finish(id uint64, status ActivityStatus, errText string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.entries) - 1; i >= 0; i-- {
		if l.entries[i].ID == id {
			e := &l.entries[i]
			e.Status = status
			e.Duration = time.Since(e.StartTime)
			e.Err = errText
			e.cancel = nil
			if errText != "" && !strings.Contains(e.Output, errText) {
				if e.Output != "" && !strings.HasSuffix(e.Output, "\n") {
					e.Output += "\n"
				}
				e.Output += errText + "\n"
			}
			return
		}
	}
}

// Cancel cancels a running operation by ID, reporting whether one was active.
func (l *ActivityLog) Cancel(id uint64) bool {
	l.mu.Lock()
	var cancel context.CancelFunc
	for i := len(l.entries) - 1; i >= 0; i-- {
		if l.entries[i].ID == id && l.entries[i].Status == ActivityRunning {
			cancel = l.entries[i].cancel
			l.entries[i].Status = ActivityCancelled
			l.entries[i].Duration = time.Since(l.entries[i].StartTime)
			l.entries[i].cancel = nil
			break
		}
	}
	l.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

// Entries returns a snapshot of entries, newest first.
func (l *ActivityLog) Entries() []ActivityEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]ActivityEntry, len(l.entries))
	for i, e := range l.entries {
		e.cancel = nil
		out[len(l.entries)-1-i] = e
	}
	return out
}

// HasRunning reports whether any recorded operation is currently running.
func (l *ActivityLog) HasRunning() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		if e.Status == ActivityRunning {
			return true
		}
	}
	return false
}

// LatestFailed reports whether the most recent recorded operation failed.
func (l *ActivityLog) LatestFailed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) == 0 {
		return false
	}
	return l.entries[len(l.entries)-1].Status == ActivityError
}

// Clear removes all finished entries while keeping any still-running ones.
func (l *ActivityLog) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.entries[:0]
	for _, e := range l.entries {
		if e.Status == ActivityRunning {
			kept = append(kept, e)
		}
	}
	l.entries = kept
}

// formatActivityCommand formats a Git invocation and its output for the log.
func formatActivityCommand(args []string, stdout, stderr string, err error) string {
	var b strings.Builder
	fmt.Fprintf(&b, "$ git %s\n", strings.Join(args, " "))
	if s := strings.TrimRight(stdout, "\r\n"); s != "" {
		b.WriteString(s)
		b.WriteByte('\n')
	}
	if s := strings.TrimRight(stderr, "\r\n"); s != "" {
		b.WriteString(s)
		b.WriteByte('\n')
	}
	if err != nil && strings.TrimSpace(stderr) == "" {
		b.WriteString(err.Error())
		b.WriteByte('\n')
	}
	return b.String()
}
