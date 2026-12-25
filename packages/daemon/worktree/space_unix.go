//go:build darwin || linux

package worktree

import (
	"context"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"golang.org/x/sys/unix"
)

const spaceDirentBufSize = 16 * 1024

var spaceDirentBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, spaceDirentBufSize)
		return &b
	},
}

func isDotOrDotDot(name []byte) bool {
	if len(name) == 1 && name[0] == '.' {
		return true
	}
	return len(name) == 2 && name[0] == '.' && name[1] == '.'
}

func joinPath(dir, name string) string {
	if len(dir) > 0 && dir[len(dir)-1] == '/' {
		return dir + name
	}
	return dir + "/" + name
}

func openDirUnix(path string, nofollow bool) (int, error) {
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC
	if nofollow {
		flags |= unix.O_NOFOLLOW
	}
	for {
		fd, err := unix.Open(path, flags, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

func readDirentUnix(fd int, buf []byte) (int, error) {
	for {
		n, err := unix.ReadDirent(fd, buf)
		if err != unix.EINTR {
			return n, err
		}
	}
}

func fstatatNoFollow(fd int, name string, st *unix.Stat_t) error {
	for {
		err := unix.Fstatat(fd, name, st, unix.AT_SYMLINK_NOFOLLOW)
		if err != unix.EINTR {
			return err
		}
	}
}

func measureSpaceWalk(ctx context.Context, cancel context.CancelFunc, dir string, maxEntries int64) ([]*spaceTopCounter, bool, error) {
	rootFD, err := openDirUnix(dir, false)
	if err != nil {
		return nil, false, &os.PathError{Op: "open", Path: dir, Err: err}
	}

	var (
		entriesCount atomic.Int64
		budgetHit    atomic.Bool
	)
	claimEntry := func() bool {
		if budgetHit.Load() || ctx.Err() != nil {
			budgetHit.Store(true)
			return false
		}
		if maxEntries > 0 && entriesCount.Add(1) > maxEntries {
			budgetHit.Store(true)
			cancel()
			return false
		}
		return true
	}

	workers := min(max(runtime.GOMAXPROCS(0), 2), 8)
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup

	var walkDir func(path string, tc *spaceTopCounter, underReclaimable bool, depth int)
	walkDir = func(path string, tc *spaceTopCounter, underReclaimable bool, depth int) {
		if budgetHit.Load() || ctx.Err() != nil {
			budgetHit.Store(true)
			return
		}
		fd, oerr := openDirUnix(path, true)
		if oerr != nil {
			// An unreadable directory is skipped rather than failing the whole measurement.
			return
		}
		bp := spaceDirentBufPool.Get().(*[]byte)
		buf := *bp

		var (
			localBytes   int64
			localReclaim int64
			subDirs      []string
			st           unix.Stat_t
			iter         int
		)
		stopped := false
		for !stopped {
			n, rerr := readDirentUnix(fd, buf)
			if rerr != nil || n <= 0 {
				break
			}
			for off := 0; off < n; {
				ino, nameBytes, dType, reclen, ok := parseNextDirent(buf[off:n])
				if !ok {
					break
				}
				off += reclen
				if ino == 0 || len(nameBytes) == 0 || isDotOrDotDot(nameBytes) {
					continue
				}
				if iter&63 == 0 && (budgetHit.Load() || ctx.Err() != nil) {
					budgetHit.Store(true)
					stopped = true
					break
				}
				iter++
				if !claimEntry() {
					stopped = true
					break
				}
				switch dType {
				case unix.DT_LNK:
					continue
				case unix.DT_DIR:
					subDirs = append(subDirs, string(nameBytes))
				case unix.DT_REG:
					nameStr := unsafe.String(unsafe.SliceData(nameBytes), len(nameBytes))
					if fstatatNoFollow(fd, nameStr, &st) == nil {
						sz := st.Size
						localBytes += sz
						if underReclaimable {
							localReclaim += sz
						}
					}
				default:
					nameStr := unsafe.String(unsafe.SliceData(nameBytes), len(nameBytes))
					if fstatatNoFollow(fd, nameStr, &st) == nil {
						switch st.Mode & unix.S_IFMT {
						case unix.S_IFLNK:
							continue
						case unix.S_IFDIR:
							subDirs = append(subDirs, string(nameBytes))
						default:
							sz := st.Size
							localBytes += sz
							if underReclaimable {
								localReclaim += sz
							}
						}
					}
				}
			}
		}
		// Release the directory FD and pooled dirent buffer BEFORE recursing into subdirectories
		// so open file descriptors stay bounded by the worker count regardless of tree depth.
		_ = unix.Close(fd)
		spaceDirentBufPool.Put(bp)

		if localBytes > 0 {
			tc.bytes.Add(localBytes)
		}
		if localReclaim > 0 {
			tc.reclaim.Add(localReclaim)
		}
		if stopped {
			return
		}
		for _, subName := range subDirs {
			if budgetHit.Load() || ctx.Err() != nil {
				budgetHit.Store(true)
				return
			}
			childPath := joinPath(path, subName)
			childReclaim := underReclaimable || git.IsRegenerableDirName(subName)
			if depth <= 2 {
				select {
				case sem <- struct{}{}:
					wg.Add(1)
					go func(p string, c *spaceTopCounter, rec bool, dep int) {
						defer func() {
							<-sem
							wg.Done()
						}()
						walkDir(p, c, rec, dep)
					}(childPath, tc, childReclaim, depth+1)
					continue
				default:
				}
			}
			walkDir(childPath, tc, childReclaim, depth+1)
		}
	}

	// Read top-level entries from rootFD first, then close rootFD before descending.
	type topSub struct {
		path string
		tc   *spaceTopCounter
	}
	var (
		counters []*spaceTopCounter
		topSubs  []topSub
		st       unix.Stat_t
	)
	bp := spaceDirentBufPool.Get().(*[]byte)
	buf := *bp
	stopped := false
	for !stopped {
		n, rerr := readDirentUnix(rootFD, buf)
		if rerr != nil || n <= 0 {
			break
		}
		for off := 0; off < n; {
			ino, nameBytes, dType, reclen, ok := parseNextDirent(buf[off:n])
			if !ok {
				break
			}
			off += reclen
			if ino == 0 || len(nameBytes) == 0 || isDotOrDotDot(nameBytes) {
				continue
			}
			if !claimEntry() {
				stopped = true
				break
			}
			name := string(nameBytes)
			tc := &spaceTopCounter{name: name}
			switch dType {
			case unix.DT_LNK:
				counters = append(counters, tc)
			case unix.DT_DIR:
				tc.isDir = true
				tc.reclaimable = git.IsRegenerableDirName(name)
				counters = append(counters, tc)
				topSubs = append(topSubs, topSub{path: joinPath(dir, name), tc: tc})
			case unix.DT_REG:
				counters = append(counters, tc)
				if fstatatNoFollow(rootFD, name, &st) == nil {
					tc.bytes.Add(st.Size)
				}
			default:
				if fstatatNoFollow(rootFD, name, &st) == nil {
					switch st.Mode & unix.S_IFMT {
					case unix.S_IFLNK:
						counters = append(counters, tc)
					case unix.S_IFDIR:
						tc.isDir = true
						tc.reclaimable = git.IsRegenerableDirName(name)
						counters = append(counters, tc)
						topSubs = append(topSubs, topSub{path: joinPath(dir, name), tc: tc})
					default:
						counters = append(counters, tc)
						tc.bytes.Add(st.Size)
					}
				} else {
					counters = append(counters, tc)
				}
			}
		}
	}
	_ = unix.Close(rootFD)
	spaceDirentBufPool.Put(bp)

	for _, sub := range topSubs {
		if budgetHit.Load() || ctx.Err() != nil {
			budgetHit.Store(true)
			break
		}
		select {
		case sem <- struct{}{}:
			wg.Add(1)
			go func(p string, c *spaceTopCounter, rec bool) {
				defer func() {
					<-sem
					wg.Done()
				}()
				walkDir(p, c, rec, 1)
			}(sub.path, sub.tc, sub.tc.reclaimable)
		default:
			walkDir(sub.path, sub.tc, sub.tc.reclaimable, 1)
		}
	}
	wg.Wait()

	return counters, budgetHit.Load(), nil
}
