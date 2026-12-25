package resources

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAttributeSumsTreesPerOwner(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	procs := []procInfo{
		{PID: 1, PPID: 0, RSS: 14512 << 10, CPUTime: 161 * time.Second, Elapsed: 291 * time.Hour},
		{PID: 412, PPID: 1, RSS: 9024 << 10, CPUTime: 310 * time.Millisecond, Elapsed: time.Hour},
		{PID: 5001, PPID: 412, RSS: 204800 << 10, CPUTime: 12 * time.Minute, Elapsed: 10 * time.Minute},
		{PID: 5002, PPID: 5001, RSS: 102400 << 10, CPUTime: time.Second, Elapsed: 10*time.Minute - time.Second},
		{PID: 5003, PPID: 5002, RSS: 51200 << 10, CPUTime: 500 * time.Millisecond, Elapsed: 30 * time.Second},
		{PID: 6000, PPID: 1, RSS: 1024 << 10, CPUTime: 10 * time.Millisecond, Elapsed: 5 * time.Second},
	}
	// 5004 claims 5001 as its parent but started long before it: its real parent exited and the PID was reused.
	procs = append(procs, procInfo{PID: 5004, PPID: 5001, RSS: 1 << 30, Elapsed: 24 * time.Hour})
	owners := []Owner{
		{Kind: protocol.ResourceKindSession, ID: "session-1", Name: "Fix checkout", WorkspaceID: "ws-1", PID: 5001, StartedAt: now.Add(-10 * time.Minute)},
		{Kind: protocol.ResourceKindTerminal, ID: "term-1", Name: "zsh", WorkspaceID: "ws-1", PID: 5003},
		{Kind: protocol.ResourceKindScript, ID: "web", WorkspaceID: "ws-1", PID: 7777},
		{Kind: protocol.ResourceKindSession, ID: "session-2", PID: 6000, StartedAt: now.Add(-time.Hour)},
	}
	res := attribute(procs, owners, now, func(p procInfo) float64 { return float64(p.PID % 10) })
	if len(res.usage) != 2 {
		t.Fatalf("usage = %+v, want the session and the terminal", res.usage)
	}
	session, term := res.usage[0], res.usage[1]
	if session.ID != "session-1" || session.PID != 5001 || session.Processes != 2 || session.MemoryBytes != (204800+102400)*1024 {
		t.Fatalf("session usage = %+v, want 5001 and 5002 without the nested terminal or the reused-PID process", session)
	}
	if session.CPUPercent != 3 || session.Name != "Fix checkout" || session.WorkspaceID != "ws-1" {
		t.Fatalf("session fields = %+v", session)
	}
	if term.ID != "term-1" || term.Processes != 1 || term.MemoryBytes != 51200*1024 {
		t.Fatalf("terminal usage = %+v", term)
	}
	if len(res.gone) != 2 || res.gone[0].ID != "web" || res.gone[1].ID != "session-2" {
		t.Fatalf("gone = %+v, want the exited script and the session whose PID was reused", res.gone)
	}
}

func TestAttributeMergesRootsOfOneOwner(t *testing.T) {
	now := time.Now()
	procs := []procInfo{
		{PID: 10, PPID: 1, RSS: 100, Elapsed: time.Minute},
		{PID: 20, PPID: 1, RSS: 50, Elapsed: time.Hour},
		{PID: 21, PPID: 20, RSS: 25, Elapsed: time.Minute},
	}
	owners := []Owner{
		{Kind: protocol.ResourceKindSession, ID: "a", PID: 10},
		{Kind: protocol.ResourceKindSession, ID: "a", PID: 20},
		{Kind: protocol.ResourceKindScript, ID: "web", WorkspaceID: "ws-1", PID: 30},
	}
	res := attribute(procs, owners, now, func(procInfo) float64 { return 0 })
	if len(res.usage) != 1 {
		t.Fatalf("usage = %+v", res.usage)
	}
	if u := res.usage[0]; u.MemoryBytes != 175 || u.Processes != 3 || u.PID != 20 {
		t.Fatalf("merged usage = %+v, want both trees under the oldest root 20", u)
	}
}
