//go:build linux

package resources

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/tklauser/go-sysconf"
	"golang.org/x/sys/unix"
)

var (
	linuxProcOnce sync.Once
	linuxClkTck   int64 = 100
	linuxPageSize uint64
	linuxBootSec  int64
)

func initLinuxProc() {
	linuxProcOnce.Do(func() {
		linuxPageSize = uint64(os.Getpagesize())
		if v, err := sysconf.Sysconf(sysconf.SC_CLK_TCK); err == nil && v > 0 {
			linuxClkTck = v
		}
		if b, err := os.ReadFile("/proc/stat"); err == nil {
			for len(b) > 0 {
				var line []byte
				if nl := bytes.IndexByte(b, '\n'); nl >= 0 {
					line = b[:nl]
					b = b[nl+1:]
				} else {
					line = b
					b = nil
				}
				if bytes.HasPrefix(line, []byte("btime ")) {
					if v, err := strconv.ParseInt(string(bytes.TrimSpace(line[6:])), 10, 64); err == nil {
						linuxBootSec = v
					}
					break
				}
			}
		}
	})
}

// listProcesses reads /proc/<pid>/stat once per process using a stack buffer,
// extracting PID, PPID, utime, stime, starttime, and RSS in a single pass.
func listProcesses(ctx context.Context) ([]procInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	initLinuxProc()
	f, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	procs := make([]procInfo, 0, len(names))
	var pathBuf [64]byte
	var statBuf [2048]byte
	for _, name := range names {
		if len(name) == 0 || name[0] < '1' || name[0] > '9' {
			continue
		}
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 {
			continue
		}
		pb := append(pathBuf[:0], "/proc/"...)
		pb = append(pb, name...)
		pb = append(pb, "/stat"...)
		fd, err := unix.Open(string(pb), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		n, rerr := unix.Read(fd, statBuf[:])
		_ = unix.Close(fd)
		if rerr != nil || n <= 0 {
			continue
		}
		if info, ok := parseLinuxProcStat(pid, statBuf[:n], now); ok {
			procs = append(procs, info)
		}
	}
	return procs, nil
}

// parseLinuxProcStat parses /proc/<pid>/stat after the last ')' (comm field).
// Fields after ") ": 0=state, 1=ppid, ..., 11=utime, 12=stime, ..., 19=starttime, ..., 21=rss.
func parseLinuxProcStat(pid int, data []byte, now time.Time) (procInfo, bool) {
	closeIdx := bytes.LastIndexByte(data, ')')
	if closeIdx < 0 || closeIdx+2 >= len(data) {
		return procInfo{}, false
	}
	rest := data[closeIdx+2:]
	var ppid int
	var utime, stime, startTicks, rssPages int64
	field := 0
	i := 0
	for i < len(rest) && field <= 21 {
		for i < len(rest) && rest[i] == ' ' {
			i++
		}
		start := i
		for i < len(rest) && rest[i] != ' ' && rest[i] != '\n' {
			i++
		}
		if start == i {
			break
		}
		switch field {
		case 1:
			v, ok := parseASCIIInt64(rest[start:i])
			if !ok {
				return procInfo{}, false
			}
			ppid = int(v)
		case 11:
			utime, _ = parseASCIIInt64(rest[start:i])
		case 12:
			stime, _ = parseASCIIInt64(rest[start:i])
		case 19:
			var ok bool
			startTicks, ok = parseASCIIInt64(rest[start:i])
			if !ok {
				return procInfo{}, false
			}
		case 21:
			rssPages, _ = parseASCIIInt64(rest[start:i])
		}
		field++
	}
	if field <= 19 {
		return procInfo{}, false
	}
	createdMs := (startTicks*1000)/linuxClkTck + linuxBootSec*1000
	elapsed := max(0, now.Sub(time.UnixMilli(createdMs)))
	var rss uint64
	if rssPages > 0 {
		rss = uint64(rssPages) * linuxPageSize
	}
	cpuTime := time.Duration((utime + stime)) * time.Second / time.Duration(linuxClkTck)
	return procInfo{
		PID:     pid,
		PPID:    ppid,
		RSS:     rss,
		CPUTime: cpuTime,
		Elapsed: elapsed,
	}, true
}

func parseASCIIInt64(b []byte) (int64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg := false
	i := 0
	if b[0] == '-' {
		neg = true
		i = 1
		if i == len(b) {
			return 0, false
		}
	}
	var v int64
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int64(c-'0')
	}
	if neg {
		v = -v
	}
	return v, true
}
