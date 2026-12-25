//go:build unix && !ios && !android

package ports

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// resolveSymlinkWithCache resolves symlinks in an already-cleaned path using a per-batch prefix cache and stack-allocated syscall.Lstat to avoid repeated ancestor stats and os.FileInfo allocations.
func resolveSymlinkWithCache(clean string, cache map[string]string) string {
	if clean == "" || clean == "/" || clean[0] != '/' {
		if r, err := filepath.EvalSymlinks(clean); err == nil {
			return r
		}
		return clean
	}
	// Find the deepest ancestor already cached.
	prefixLen := 0
	resolved := ""
	for i := strings.LastIndexByte(clean, '/'); i > 0; i = strings.LastIndexByte(clean[:i], '/') {
		if r, ok := cache[clean[:i]]; ok {
			prefixLen = i
			resolved = r
			break
		}
	}

	// Walk remaining components forward, caching every verified prefix.
	pos := prefixLen
	for pos < len(clean) {
		nextSlash := strings.IndexByte(clean[pos+1:], '/')
		var end int
		if nextSlash < 0 {
			end = len(clean)
		} else {
			end = pos + 1 + nextSlash
		}
		comp := clean[pos+1 : end]
		rawPrefix := clean[:end]

		var candidate string
		if resolved == "" {
			candidate = rawPrefix
		} else if resolved == clean[:pos] {
			candidate = rawPrefix
		} else if resolved == "/" {
			candidate = "/" + comp
		} else {
			candidate = resolved + "/" + comp
		}

		var st syscall.Stat_t
		if err := syscall.Lstat(candidate, &st); err != nil {
			// Path component does not exist or cannot be statted: preserve EvalSymlinks error fallback.
			return clean
		}
		if st.Mode&syscall.S_IFMT == syscall.S_IFLNK {
			r, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				return clean
			}
			resolved = r
		} else {
			resolved = candidate
		}
		cache[rawPrefix] = resolved
		pos = end
	}
	return resolved
}

func scanPlatform(ctx context.Context, hints []WorkspaceHint) []protocol.ListeningPort {
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	ports := scanViaLsof(tctx)
	if len(ports) == 0 {
		ports = scanViaSS(tctx)
	}
	if len(ports) == 0 {
		return nil
	}

	// Resolve process CWDs in bulk (or per PID via /proc on Linux / lsof on macOS) for workspace matching.
	if len(hints) > 0 {
		pidSet := make(map[int]struct{}, len(ports))
		for _, p := range ports {
			if p.PID > 0 {
				pidSet[p.PID] = struct{}{}
			}
		}
		cwds := resolvePIDCwds(tctx, pidSet)
		assignWorkspaces(ports, cwds, hints)
	}
	return SortAndDedupe(ports)
}

func scanViaLsof(ctx context.Context) []protocol.ListeningPort {
	bin, err := exec.LookPath("lsof")
	if err != nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, bin, "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn")
	var out bytes.Buffer
	cmd.Stdout = &out
	_ = cmd.Run() // lsof may exit 1 if partial permissions, stdout still has accessible listeners.
	if out.Len() == 0 {
		return nil
	}

	var (
		res     []protocol.ListeningPort
		curPID  int
		curProc string
	)
	for _, line := range strings.Split(out.String(), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			curPID, _ = strconv.Atoi(strings.TrimSpace(line[1:]))
			curProc = ""
		case 'c':
			curProc = strings.TrimSpace(line[1:])
		case 'n':
			addr := strings.TrimSpace(line[1:])
			port := parsePortFromAddr(addr)
			if port > 0 {
				res = append(res, protocol.ListeningPort{
					Port:    port,
					PID:     curPID,
					Process: curProc,
					Address: addr,
					URL:     fmt.Sprintf("http://127.0.0.1:%d", port),
				})
			}
		}
	}
	return res
}

func scanViaSS(ctx context.Context) []protocol.ListeningPort {
	bin, err := exec.LookPath("ss")
	if err != nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, bin, "-tlnpH")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	var res []protocol.ListeningPort
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		addr := fields[3]
		port := parsePortFromAddr(addr)
		if port <= 0 {
			continue
		}
		procName := ""
		pid := 0
		if len(fields) >= 6 {
			meta := fields[5]
			if i := strings.Index(meta, "((\""); i >= 0 {
				rest := meta[i+3:]
				if j := strings.Index(rest, "\""); j > 0 {
					procName = rest[:j]
				}
			}
			if i := strings.Index(meta, "pid="); i >= 0 {
				rest := meta[i+4:]
				end := strings.IndexAny(rest, ",)")
				if end > 0 {
					pid, _ = strconv.Atoi(rest[:end])
				}
			}
		}
		res = append(res, protocol.ListeningPort{
			Port:    port,
			PID:     pid,
			Process: procName,
			Address: addr,
			URL:     fmt.Sprintf("http://127.0.0.1:%d", port),
		})
	}
	return res
}

func parsePortFromAddr(addr string) int {
	// Handles "*:3000", "127.0.0.1:8080", "[::1]:5173", "127.0.0.1:3000 (LISTEN)"
	if sp := strings.IndexByte(addr, ' '); sp > 0 {
		addr = addr[:sp]
	}
	colon := strings.LastIndexByte(addr, ':')
	if colon < 0 || colon+1 >= len(addr) {
		return 0
	}
	p, err := strconv.Atoi(addr[colon+1:])
	if err != nil || p <= 0 || p > 65535 {
		return 0
	}
	return p
}

func resolvePIDCwds(ctx context.Context, pidSet map[int]struct{}) map[int]string {
	cwds := make(map[int]string, len(pidSet))
	if len(pidSet) == 0 {
		return cwds
	}
	// Fast path on Linux: /proc/<pid>/cwd
	remaining := make([]string, 0, len(pidSet))
	if runtime.GOOS == "linux" {
		for pid := range pidSet {
			if target, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd"); err == nil && target != "" {
				cwds[pid] = target
			} else {
				remaining = append(remaining, strconv.Itoa(pid))
			}
		}
	} else {
		for pid := range pidSet {
			remaining = append(remaining, strconv.Itoa(pid))
		}
	}
	if len(remaining) == 0 {
		return cwds
	}
	// macOS / BSD path: single batched lsof call for all PIDs
	bin, err := exec.LookPath("lsof")
	if err != nil {
		return cwds
	}
	cmd := exec.CommandContext(ctx, bin, "-a", "-p", strings.Join(remaining, ","), "-d", "cwd", "-Fn")
	var out bytes.Buffer
	cmd.Stdout = &out
	_ = cmd.Run()
	curPID := 0
	for _, line := range strings.Split(out.String(), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			curPID, _ = strconv.Atoi(strings.TrimSpace(line[1:]))
		case 'n':
			if curPID > 0 {
				cwds[curPID] = strings.TrimSpace(line[1:])
			}
		}
	}
	return cwds
}
