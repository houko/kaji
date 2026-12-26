//go:build !js

package hub

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"golang.org/x/text/cases"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Manager manages Connected Hosts (Hub federation), Directory Sync, and Push Notification delivery.
type Manager struct {
	store   *store.Store
	httpCli *http.Client

	pushMu      sync.RWMutex
	pushLoaded  bool
	pushDevices []protocol.PushDevice
}

func NewManager(st *store.Store) *Manager {
	var transport http.RoundTripper = http.DefaultTransport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr := base.Clone()
		tr.MaxIdleConns = 64
		tr.MaxIdleConnsPerHost = 16
		transport = tr
	}
	return &Manager{
		store:   st,
		httpCli: &http.Client{Timeout: 6 * time.Second, Transport: transport},
	}
}

// --- Connected Hosts ---

func (m *Manager) ListHosts() ([]protocol.ConnectedHost, error) {
	return m.store.ListConnectedHosts()
}

func (m *Manager) AddHost(h protocol.ConnectedHost) (protocol.ConnectedHost, error) {
	address, err := hostURL(h.URL)
	if err != nil {
		return protocol.ConnectedHost{}, err
	}
	h.URL = address
	h.FromFleet = false
	if known, ok, err := m.learnedHost(address); err != nil {
		return protocol.ConnectedHost{}, err
	} else if ok && strings.TrimSpace(h.ID) == "" {
		// The user adds a host that another daemon told this one about: it becomes the user's own instead of a second one.
		h.ID, h.ServerID, h.Version, h.CreatedAt = known.ID, known.ServerID, known.Version, known.CreatedAt
		h.Name = cmp.Or(strings.TrimSpace(h.Name), known.Name)
		if err := m.store.JoinFleet(h.ServerID); err != nil {
			return protocol.ConnectedHost{}, err
		}
	}
	if strings.TrimSpace(h.ID) == "" {
		h.ID = "host-" + uuid.NewString()[:8]
	}
	if strings.TrimSpace(h.Name) == "" {
		h.Name = protocol.URLWithoutPassword(anytls.Redact(h.URL))
	}
	if h.Status == "" {
		h.Status = "unknown"
	}
	return m.store.SaveConnectedHost(h)
}

// hostURL completes the address of a connected host to the URL its link dials: host:port, as --host takes it, and an http:// address become ws://host:port/ws. An error does not repeat the address, which can hold a credential and would reach the log.
func hostURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("host url is required")
	}
	if strings.HasPrefix(raw, "ssh://") {
		if _, err := sshtunnel.ParseURI(raw); err != nil {
			return "", errors.New("the ssh:// address of the host is not valid; it looks like ssh://user@host:22?daemonPort=6767")
		}
		return raw, nil
	}
	if anytls.IsURI(raw) {
		t, err := anytls.ParseURI(raw)
		if err != nil {
			return "", err
		}
		return raw, t.Check()
	}
	bare := !strings.Contains(raw, "://")
	if bare {
		raw = "ws://" + raw
	}
	u, err := url.Parse(raw)
	invalid := errors.New("a host needs an address such as 192.168.1.20:6767, or a ws://, wss://, anytls:// or ssh:// URL")
	// A name alone says neither the port nor that it is an address at all.
	if err != nil || u.Hostname() == "" || bare && u.Port() == "" {
		return "", invalid
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", invalid
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/ws"
	}
	return u.String(), nil
}

func (m *Manager) RemoveHost(id string) error {
	return m.store.DeleteConnectedHost(id)
}

// RemoveHostFromFleet removes a host here and, through Fleet, on every daemon of the fleet.
func (m *Manager) RemoveHostFromFleet(id string) error {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return err
	}
	for _, h := range hosts {
		// Recorded first: a host that is deleted without it would come back with the next exchange.
		if h.ID == id && h.ServerID != "" && !ownedByOneDaemon(h) {
			if err := m.store.LeaveFleet(h.ServerID); err != nil {
				return err
			}
		}
	}
	return m.store.DeleteConnectedHost(id)
}

// learnedHost finds the host at url that another daemon told this one about.
func (m *Manager) learnedHost(url string) (protocol.ConnectedHost, bool, error) {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return protocol.ConnectedHost{}, false, err
	}
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.FromFleet && h.URL == url })
	if i < 0 {
		return protocol.ConnectedHost{}, false, nil
	}
	return hosts[i], true, nil
}

// ProbeHosts checks `/health` across all registered hosts concurrently and updates their online/offline status and latency.
func (m *Manager) ProbeHosts(ctx context.Context) ([]protocol.ConnectedHost, error) {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return nil, err
	}
	if len(hosts) == 0 {
		return hosts, nil
	}
	const maxConcurrentProbes = 16
	workers := min(len(hosts), maxConcurrentProbes)
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i := range hosts {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()
			m.probeOneHost(ctx, &hosts[idx])
		}(i)
	}
	wg.Wait()
	return hosts, nil
}

func (m *Manager) probeOneHost(ctx context.Context, h *protocol.ConnectedHost) {
	healthURL := wsToHealthURL(h.URL)
	httpCli := m.httpCli
	if strings.HasPrefix(strings.TrimSpace(h.URL), "ssh://") {
		// SSH hosts answer /health on the remote loopback, reached through `ssh -W`.
		t, err := sshtunnel.ParseURI(h.URL)
		if err != nil {
			return
		}
		hc, base, err := client.SSHHTTPClient(t)
		if err != nil {
			return
		}
		hc.Timeout = 15 * time.Second
		httpCli, healthURL = hc, base+"/health"
	} else if anytls.IsURI(h.URL) {
		t, err := anytls.ParseURI(h.URL)
		if err != nil {
			return
		}
		hc, base, err := client.AnyTLSHTTPClient(t)
		if err != nil {
			return
		}
		hc.Timeout = 15 * time.Second
		httpCli, healthURL = hc, base+"/health"
	}
	if healthURL == "" {
		return
	}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return
	}
	if h.AuthToken != "" {
		req.Header.Set("X-Kaji-Token", h.AuthToken)
	}
	resp, err := httpCli.Do(req)
	if err != nil {
		h.Status = "offline"
		*h, _ = m.store.SaveConnectedHost(*h)
		return
	}
	var info struct {
		Status   string `json:"status"`
		ServerID string `json:"serverId"`
		Version  string `json:"version"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&info)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	h.LatencyMs = time.Since(start).Milliseconds()
	if resp.StatusCode == http.StatusOK {
		now := time.Now().UTC()
		h.Status = "online"
		h.ServerID = info.ServerID
		h.Version = info.Version
		h.LastSeenAt = &now
	} else {
		h.Status = "offline"
	}
	*h, _ = m.store.SaveConnectedHost(*h)
}

func wsToHealthURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	u = strings.Replace(u, "wss://", "https://", 1)
	u = strings.Replace(u, "ws://", "http://", 1)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = "http://" + u
	}
	u = strings.TrimSuffix(u, "/ws")
	return strings.TrimRight(u, "/") + "/health"
}

// --- Directory Sync (Local & Cross-Host over WebSocket / SSH) ---

// SyncDirectory synchronizes files locally or across hosts when TargetHostID is set.
func (m *Manager) SyncDirectory(req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
	return m.SyncDirectoryWithContext(context.Background(), req)
}

// SyncDirectoryWithContext performs local or cross-host SHA-256 incremental directory sync. Deleting extra files never happens on a guess: the source must exist and be readable as a whole, and nothing that sync leaves out is deleted.
func (m *Manager) SyncDirectoryWithContext(ctx context.Context, req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
	req.Direction = strings.ToLower(strings.TrimSpace(req.Direction))
	remote := strings.TrimSpace(req.TargetHostID) != ""
	switch {
	case req.Direction != "" && req.Direction != "push" && req.Direction != "pull":
		return protocol.DirectorySyncResult{}, fmt.Errorf("sync direction must be push or pull, not %q", req.Direction)
	case req.Direction == "pull" && !remote:
		return protocol.DirectorySyncResult{}, errors.New("a pull needs the connected host to pull from")
	}
	if remote {
		return m.syncRemoteDirectory(ctx, req)
	}
	return m.syncLocalDirectory(req)
}

func (m *Manager) syncLocalDirectory(req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
	res := protocol.DirectorySyncResult{DryRun: req.DryRun}
	src, err := syncRoot(req.SourceDir)
	if errors.Is(err, os.ErrNotExist) {
		return res, fmt.Errorf("source directory %q not found", req.SourceDir)
	}
	if err != nil {
		return res, err
	}
	dst, err := syncRoot(req.TargetDir)
	if errors.Is(err, os.ErrNotExist) {
		dst, err = newDirPath(req.TargetDir)
	}
	if err != nil {
		return res, err
	}
	if src == dst {
		return res, errors.New("source and target directories must differ")
	}
	if insideDir(src, dst) || insideDir(dst, src) {
		return res, errors.New("source and target directories must not contain each other")
	}
	from, err := scanSyncDir(src, req.Exclude, true)
	if err == nil {
		err = readableSource(from)
	}
	if err != nil {
		return res, err
	}
	to, err := scanSyncDir(dst, req.Exclude, false)
	if err != nil {
		return res, err
	}
	toCopy, toDelete, err := planSync(from, to, req.DeleteExtra, &res)
	if err != nil || req.DryRun {
		return res, err
	}
	paths := slices.Clone(toDelete)
	for _, f := range toCopy {
		paths = append(paths, f.RelPath)
	}
	if err := checkSyncTargets(dst, paths); err != nil {
		return res, fmt.Errorf("nothing was changed: %w", err)
	}
	for _, rel := range toDelete {
		if err := removeSyncFile(dst, rel); err != nil {
			return res, err
		}
	}
	for _, f := range toCopy {
		if err := copySyncFile(filepath.Join(src, filepath.FromSlash(f.RelPath)), dst, f.RelPath, os.FileMode(f.Mode)); err != nil {
			return res, err
		}
	}
	return res, nil
}

type stringArena struct {
	cur     []byte
	slabCap int
}

func (a *stringArena) intern(b []byte) string {
	n := len(b)
	if n == 0 {
		return ""
	}
	if cap(a.cur)-len(a.cur) < n {
		slab := a.slabCap
		if slab <= 0 {
			slab = 32 * 1024
		}
		a.cur = make([]byte, 0, max(slab, n))
	}
	start := len(a.cur)
	a.cur = append(a.cur, b...)
	// Safe because chunks are strictly append-only and never overwritten after interning.
	return unsafe.String(unsafe.SliceData(a.cur[start:]), n)
}

func foldPathCaseNFD(p string, fold cases.Caser, arena *stringArena, midCache map[string]string, buf1, buf2, buf3 *[]byte) string {
	firstNonASCII := -1
	hasUpper := false
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c >= 0x80 {
			firstNonASCII = i
			break
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		}
	}
	if firstNonASCII < 0 {
		if !hasUpper {
			return p
		}
		b := *buf1
		if cap(b) < len(p) {
			b = make([]byte, len(p))
		} else {
			b = b[:len(p)]
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			b[i] = c
		}
		*buf1 = b
		return arena.intern(b)
	}

	lastNonASCII := len(p) - 1
	for lastNonASCII > firstNonASCII && p[lastNonASCII] < 0x80 {
		lastNonASCII--
	}
	midStart := firstNonASCII
	if midStart > 0 && p[midStart-1] != '/' {
		midStart--
	}
	midEnd := lastNonASCII + 1
	midRaw := p[midStart:midEnd]

	midFolded, hit := midCache[midRaw]
	if !hit {
		b1 := norm.NFD.AppendString((*buf1)[:0], midRaw)
		*buf1 = b1

		b2 := *buf2
		if cap(b2) < len(b1)*2+16 {
			b2 = make([]byte, len(b1)*2+16)
		} else {
			b2 = b2[:cap(b2)]
		}
		var nDst int
		for {
			fold.Reset()
			var err error
			nDst, _, err = fold.Transform(b2, b1, true)
			if err == transform.ErrShortDst {
				b2 = make([]byte, len(b2)*2)
				continue
			}
			break
		}
		*buf2 = b2
		foldedBytes := b2[:nDst]
		if !norm.NFD.IsNormal(foldedBytes) {
			b3 := norm.NFD.Append((*buf3)[:0], foldedBytes...)
			*buf3 = b3
			foldedBytes = b3
		}
		midFolded = arena.intern(foldedBytes)
		if len(midCache) < 1024 {
			midCache[midRaw] = midFolded
		}
	}

	if midFolded == midRaw {
		hasUpper := false
		for i := 0; i < midStart; i++ {
			if p[i] >= 'A' && p[i] <= 'Z' {
				hasUpper = true
				break
			}
		}
		if !hasUpper {
			for i := midEnd; i < len(p); i++ {
				if p[i] >= 'A' && p[i] <= 'Z' {
					hasUpper = true
					break
				}
			}
		}
		if !hasUpper {
			return p
		}
	}

	totalLen := midStart + len(midFolded) + (len(p) - midEnd)
	out := *buf1
	if cap(out) < totalLen {
		out = make([]byte, totalLen)
	} else {
		out = out[:totalLen]
	}
	if !hasUpper {
		copy(out[:midStart], p[:midStart])
	} else {
		for i := 0; i < midStart; i++ {
			c := p[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			out[i] = c
		}
	}
	copy(out[midStart:], midFolded)
	tailOff := midStart + len(midFolded)
	for i := midEnd; i < len(p); i++ {
		c := p[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[tailOff+i-midEnd] = c
	}
	*buf1 = out
	if string(out) == p {
		return p
	}
	return arena.intern(out)
}

func foldPathNFD(p string, arena *stringArena, buf1 *[]byte) string {
	firstNonASCII := -1
	for i := 0; i < len(p); i++ {
		if p[i] >= 0x80 {
			firstNonASCII = i
			break
		}
	}
	if firstNonASCII < 0 {
		return p
	}
	b := norm.NFD.AppendString((*buf1)[:0], p)
	*buf1 = b
	if string(b) == p {
		return p
	}
	return arena.intern(b)
}

func foldPathCase(p string, arena *stringArena, buf1 *[]byte) string {
	hasUpper := false
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c >= 0x80 {
			return strings.ToLower(p)
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		}
	}
	if !hasUpper {
		return p
	}
	b := *buf1
	if cap(b) < len(p) {
		b = make([]byte, len(p))
	} else {
		b = b[:len(p)]
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	*buf1 = b
	return arena.intern(b)
}

// forEachFolderAbove visits each ancestor folder of a slash-separated relative path, innermost first, without allocating a slice.
// Returning false stops the walk early.
func forEachFolderAbove(p string, fn func(dir string) bool) {
	for i := strings.LastIndexByte(p, '/'); i > 0; i = strings.LastIndexByte(p[:i], '/') {
		if !fn(p[:i]) {
			return
		}
	}
}

type planSyncScratch struct {
	fold cases.Caser
	buf1 []byte
	buf2 []byte
	buf3 []byte
}

var planSyncScratchPool = sync.Pool{
	New: func() any {
		return &planSyncScratch{
			fold: cases.Fold(),
			buf1: make([]byte, 0, 256),
			buf2: make([]byte, 0, 512),
			buf3: make([]byte, 0, 256),
		}
	},
}

func slashDepthBit(p string) uint64 {
	d := strings.Count(p, "/")
	if d >= 63 {
		return 1 << 63
	}
	return uint64(1) << uint(d)
}

// planSync compares two manifests by content and records in res what makes the target equal the source. It returns the files to copy and, with deleteExtra, the target's files to delete. Those have to go first: one that became a folder, or that the target's disk takes for the same file under another spelling, is in the place of a copy.
func planSync(from, to protocol.DirSyncManifestResponse, deleteExtra bool, res *protocol.DirectorySyncResult) (toCopy []protocol.DirSyncFileMeta, toDelete []string, err error) {
	res.TargetReadError = to.ReadError
	// place is what tells one path from another on the target's disk.
	var (
		place   func(string) string
		arena   stringArena
		scratch *planSyncScratch
	)
	if to.FoldsForm || to.FoldsCase {
		scratch = planSyncScratchPool.Get().(*planSyncScratch)
		defer func() {
			if cap(scratch.buf1) > 16*1024 {
				scratch.buf1 = nil
			}
			if cap(scratch.buf2) > 16*1024 {
				scratch.buf2 = nil
			}
			if cap(scratch.buf3) > 16*1024 {
				scratch.buf3 = nil
			}
			planSyncScratchPool.Put(scratch)
		}()
	}
	switch {
	case to.FoldsForm && to.FoldsCase:
		// The Mac's disks also take ß for ss. Pure ASCII spans skip NFD and full Unicode case folding.
		cache := make(map[string]string, max(len(from.Files), len(to.Files)))
		midCache := make(map[string]string, 16)
		place = func(p string) string {
			if cached, ok := cache[p]; ok {
				return cached
			}
			out := foldPathCaseNFD(p, scratch.fold, &arena, midCache, &scratch.buf1, &scratch.buf2, &scratch.buf3)
			cache[p] = out
			return out
		}
	case to.FoldsForm:
		cache := make(map[string]string, max(len(from.Files), len(to.Files)))
		place = func(p string) string {
			if cached, ok := cache[p]; ok {
				return cached
			}
			out := foldPathNFD(p, &arena, &scratch.buf1)
			cache[p] = out
			return out
		}
	case to.FoldsCase:
		place = func(p string) string {
			return foldPathCase(p, &arena, &scratch.buf1)
		}
	default:
		place = func(p string) string { return p }
	}
	type placedSet struct {
		exact    map[string]bool
		hasSlash bool
	}
	places := func(paths []string) placedSet {
		if len(paths) == 0 {
			return placedSet{}
		}
		out := make(map[string]bool, len(paths))
		hasSlash := false
		for _, p := range paths {
			pl := place(p)
			out[pl] = true
			if strings.IndexByte(pl, '/') >= 0 {
				hasSlash = true
			}
		}
		return placedSet{exact: out, hasSlash: hasSlash}
	}
	withinPlaced := func(set placedSet, placed string) bool {
		if len(set.exact) == 0 {
			return false
		}
		if set.exact[placed] {
			return true
		}
		if !set.hasSlash {
			if slash := strings.IndexByte(placed, '/'); slash > 0 {
				return set.exact[placed[:slash]]
			}
			return false
		}
		for i := strings.LastIndexByte(placed, '/'); i > 0; i = strings.LastIndexByte(placed[:i], '/') {
			if set.exact[placed[:i]] {
				return true
			}
		}
		return false
	}
	sourceLeftOut, targetLeftOut := places(from.LeftOut), places(to.LeftOut)

	toPlaced := make([]string, len(to.Files))
	target := make(map[string]int, len(to.Files))
	// folders tells which of the target's folders hold something that sync leaves out, and so cannot make way for a file.
	folders := make(map[string]bool, len(to.Files)/4+len(to.LeftOut)+8)
	var targetDepthMask, folderDepthMask uint64
	for i := range to.Files {
		at := place(to.Files[i].RelPath)
		toPlaced[i] = at
		target[at] = i
		targetDepthMask |= slashDepthBit(at)
		for idx := strings.LastIndexByte(at, '/'); idx > 0; idx = strings.LastIndexByte(at[:idx], '/') {
			dir := at[:idx]
			if _, exists := folders[dir]; exists {
				break
			}
			folders[dir] = false
			folderDepthMask |= slashDepthBit(dir)
		}
	}
	for _, p := range to.LeftOut {
		at := place(p)
		for idx := strings.LastIndexByte(at, '/'); idx > 0; idx = strings.LastIndexByte(at[:idx], '/') {
			dir := at[:idx]
			if folders[dir] {
				break
			}
			folders[dir] = true
			folderDepthMask |= slashDepthBit(dir)
		}
	}

	// kept gives the target's spelling of the folders that a sync leaves there, because something in them stays.
	var kept map[string]string
	keepAbove := func(p string) {
		for idx := strings.LastIndexByte(p, '/'); idx > 0; idx = strings.LastIndexByte(p[:idx], '/') {
			dir := p[:idx]
			k := place(dir)
			if kept == nil {
				kept = make(map[string]string, 8)
			} else if _, exists := kept[k]; exists {
				break
			}
			kept[k] = dir
		}
	}
	for _, p := range to.LeftOut {
		keepAbove(p)
	}
	if len(sourceLeftOut.exact) > 0 {
		for i := range to.Files {
			if withinPlaced(sourceLeftOut, toPlaced[i]) {
				keepAbove(to.Files[i].RelPath)
			}
		}
	}
	// inTarget is the path under which the target lists the source file p once it has it.
	inTarget := func(p string) string {
		if len(kept) == 0 {
			return p
		}
		for idx := strings.LastIndexByte(p, '/'); idx > 0; idx = strings.LastIndexByte(p[:idx], '/') {
			dir := p[:idx]
			if spelled, ok := kept[place(dir)]; ok {
				return spelled + p[len(dir):]
			}
		}
		return p
	}

	// Of source files that would share a place, the one the target has already gets it.
	fromPlaced := make([]string, len(from.Files))
	fromDepths := make([]uint8, len(from.Files))
	var fromInTarget []string
	if len(kept) > 0 {
		fromInTarget = make([]string, len(from.Files))
	}
	owner := make(map[string]int, len(from.Files))
	var ownerDepthMask uint64
	hadDuplicateOwner := false
	for i := range from.Files {
		rel := from.Files[i].RelPath
		it := rel
		if len(kept) > 0 {
			it = inTarget(rel)
			fromInTarget[i] = it
		}
		at := place(rel)
		fromPlaced[i] = at
		d := strings.Count(at, "/")
		if d > 63 {
			d = 63
		}
		fromDepths[i] = uint8(d)
		ownerDepthMask |= uint64(1) << uint(d)
		if _, hasOwner := owner[at]; !hasOwner {
			owner[at] = i
		} else {
			hadDuplicateOwner = true
			if tidx, ok := target[at]; ok && to.Files[tidx].RelPath == it {
				owner[at] = i
			}
		}
	}

	for i := range from.Files {
		f := &from.Files[i]
		at := fromPlaced[i]
		d := fromDepths[i]
		dBit := uint64(1) << d
		var lowerMask uint64
		if d >= 63 {
			lowerMask = ^uint64(0)
		} else {
			lowerMask = dBit - 1
		}
		parentIsOwner := false
		if ownerDepthMask&lowerMask != 0 {
			for idx := strings.LastIndexByte(at, '/'); idx > 0; idx = strings.LastIndexByte(at[:idx], '/') {
				if _, ok := owner[at[:idx]]; ok {
					parentIsOwner = true
					break
				}
			}
		}
		notOwner := false
		if hadDuplicateOwner {
			if ownerIdx, ok := owner[at]; !ok || from.Files[ownerIdx].RelPath != f.RelPath {
				notOwner = true
			}
		}
		if notOwner || parentIsOwner || withinPlaced(targetLeftOut, at) {
			res.LeftOut = append(res.LeftOut, f.RelPath)
			continue
		}
		if folderDepthMask&dBit != 0 {
			if keeps, isFolder := folders[at]; keeps {
				return nil, nil, fmt.Errorf("nothing was changed: %s is a file in the source, but in the target a folder with links or other entries that sync leaves alone", f.RelPath)
			} else if isFolder && !deleteExtra {
				return nil, nil, fmt.Errorf("nothing was changed: %s is a file in the source and a folder in the target, which only a sync that deletes extra files can replace", f.RelPath)
			}
		}
		if !deleteExtra && targetDepthMask&lowerMask != 0 {
			for idx := strings.LastIndexByte(at, '/'); idx > 0; idx = strings.LastIndexByte(at[:idx], '/') {
				if tidx, isFile := target[at[:idx]]; isFile {
					return nil, nil, fmt.Errorf("nothing was changed: %s is a folder in the source and a file in the target, which only a sync that deletes extra files can replace", to.Files[tidx].RelPath)
				}
			}
		}
		tidx, exists := target[at]
		if exists {
			old := &to.Files[tidx]
			it := f.RelPath
			if len(fromInTarget) > 0 {
				it = fromInTarget[i]
			}
			if deleteExtra && old.RelPath != it {
				// The other spelling is deleted.
				exists = false
			} else if old.SHA256 == f.SHA256 {
				res.Skipped++
				continue
			}
		}
		toCopy = append(toCopy, *f)
		res.Bytes += f.Size
		if exists {
			res.Updated = append(res.Updated, f.RelPath)
		} else {
			res.Copied = append(res.Copied, f.RelPath)
		}
	}
	if deleteExtra {
		if !hadDuplicateOwner {
			// When place() is injective over from.Files, owner[toPlaced[i]] uniquely identifies
			// the only source file that could match to.Files[i].RelPath, avoiding a duplicate source map.
			for i := range to.Files {
				inSource := false
				if idx, ok := owner[toPlaced[i]]; ok {
					it := from.Files[idx].RelPath
					if len(fromInTarget) > 0 {
						it = fromInTarget[idx]
					}
					inSource = it == to.Files[i].RelPath
				}
				if !inSource && !withinPlaced(sourceLeftOut, toPlaced[i]) {
					toDelete = append(toDelete, to.Files[i].RelPath)
				}
			}
		} else {
			source := make(map[string]struct{}, len(from.Files))
			for i := range from.Files {
				it := from.Files[i].RelPath
				if len(fromInTarget) > 0 {
					it = fromInTarget[i]
				}
				source[it] = struct{}{}
			}
			for i := range to.Files {
				if _, ok := source[to.Files[i].RelPath]; !ok && !withinPlaced(sourceLeftOut, toPlaced[i]) {
					toDelete = append(toDelete, to.Files[i].RelPath)
				}
			}
		}
		res.Deleted = toDelete
	}
	return toCopy, toDelete, nil
}

// foldersAbove lists the folders a slash-separated relative path is in, the innermost first.
func foldersAbove(p string) []string {
	var out []string
	for i := strings.LastIndexByte(p, '/'); i > 0; i = strings.LastIndexByte(p[:i], '/') {
		out = append(out, p[:i])
	}
	return out
}

// readableSource refuses a source with an unreadable part, whose files would look deleted.
func readableSource(man protocol.DirSyncManifestResponse) error {
	if man.ReadError != "" {
		return fmt.Errorf("the source cannot be read as a whole, so nothing was changed: %s", man.ReadError)
	}
	return nil
}

// syncRoot checks one side's directory and resolves links to it, which a walk would not follow. A relative path is refused: it would start at the directory the daemon happens to run in.
func syncRoot(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("sync directory %q must be an absolute path", dir)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("sync directory %q is not a directory", dir)
	}
	return root, nil
}

// newDirPath resolves the links of the part of dir that exists already.
func newDirPath(dir string) (string, error) {
	dir = filepath.Clean(dir)
	parent := filepath.Dir(dir)
	if parent == dir {
		return dir, nil
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if errors.Is(err, os.ErrNotExist) {
		resolved, err = newDirPath(parent)
	}
	return filepath.Join(resolved, filepath.Base(dir)), err
}

func insideDir(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && filepath.IsLocal(rel)
}

// BuildManifest scans dir and computes SHA-256 hashes for incremental cross-host sync.
func (m *Manager) BuildManifest(dir string, extraExcludes []string) (protocol.DirSyncManifestResponse, error) {
	return scanSyncDir(dir, extraExcludes, false)
}

// scanSyncDir lists the files of dir with their hashes. A directory that does not exist is an empty manifest without Found. With followLinks a link to a file counts as that file; any other link or special file is left out, and so is Kaji's own database.
func scanSyncDir(dir string, extraExcludes []string, followLinks bool) (protocol.DirSyncManifestResponse, error) {
	var out protocol.DirSyncManifestResponse
	root, err := syncRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		out.FoldsCase, out.FoldsForm = foldsCase(dir), foldsForm
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Found = true
	out.FoldsCase, out.FoldsForm = foldsCase(root), foldsForm
	excludeSet := make(map[string]struct{}, 3+len(extraExcludes))
	excludeSet[".git"] = struct{}{}
	excludeSet["node_modules"] = struct{}{}
	excludeSet[".nsgo"] = struct{}{}
	for _, ex := range extraExcludes {
		excludeSet[ex] = struct{}{}
	}
	unreadable := func(err error) {
		// A file that vanished during the scan is gone, not unreadable.
		if out.ReadError == "" && !errors.Is(err, os.ErrNotExist) {
			out.ReadError = err.Error()
		}
	}
	type pendingFile struct {
		abs      string
		meta     protocol.DirSyncFileMeta
		needStat bool
		leftOut  bool
		err      error
	}
	rootPrefixLen := len(root)
	if rootPrefixLen > 0 && root[rootPrefixLen-1] != filepath.Separator {
		rootPrefixLen++
	}
	pending := make([]pendingFile, 0, 256)
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, werr error) error {
		if p == root {
			return werr
		}
		var rel string
		if len(p) > rootPrefixLen {
			rel = p[rootPrefixLen:]
		} else {
			var rerr error
			rel, rerr = filepath.Rel(root, p)
			if rerr != nil {
				return rerr
			}
		}
		if _, skip := excludeSet[d.Name()]; skip {
			out.LeftOut = append(out.LeftOut, filepath.ToSlash(rel))
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if _, skip := excludeSet[rel]; skip {
			out.LeftOut = append(out.LeftOut, filepath.ToSlash(rel))
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if werr != nil {
			unreadable(werr)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		// Fast path on Unix: when WalkDir already knows this is a regular file from d_type,
		// skip d.Info() (os.Lstat) and defer store.OwnFile + fstat(fd) to the parallel hashing workers.
		if runtime.GOOS != "windows" && d.Type().IsRegular() {
			relSlash := rel
			if filepath.Separator != '/' {
				relSlash = filepath.ToSlash(rel)
			}
			pending = append(pending, pendingFile{
				abs:      p,
				needStat: true,
				meta: protocol.DirSyncFileMeta{
					RelPath: relSlash,
				},
			})
			return nil
		}
		info, err := d.Info()
		if err != nil {
			unreadable(err)
			return nil
		}
		if followLinks && info.Mode()&os.ModeSymlink != 0 {
			if target, err := os.Stat(p); err == nil {
				info = target
			}
		}
		if filepath.Separator != '/' {
			rel = filepath.ToSlash(rel)
		}
		if !info.Mode().IsRegular() || store.OwnFile(p) {
			out.LeftOut = append(out.LeftOut, rel)
			return nil
		}
		pending = append(pending, pendingFile{
			abs: p,
			meta: protocol.DirSyncFileMeta{
				RelPath: rel,
				Size:    info.Size(),
				Mode:    uint32(info.Mode().Perm()),
				ModTime: info.ModTime().Unix(),
			},
		})
		return nil
	})
	if err != nil {
		return out, err
	}
	processOne := func(pf *pendingFile, w *hashWorker, arena *stringArena) {
		if pf.needStat {
			if store.OwnFile(pf.abs) {
				pf.leftOut = true
				return
			}
			size, mode, modTime, sum, isReg, usedFast, herr := hashRegularFileFast(pf.abs, w, arena)
			if usedFast {
				if herr != nil {
					pf.err = herr
				} else if !isReg {
					pf.leftOut = true
				} else {
					pf.meta.Size = size
					pf.meta.Mode = mode
					pf.meta.ModTime = modTime
					pf.meta.SHA256 = sum
				}
				return
			}
		}
		sum, herr := fileSHA256With(pf.abs, w, arena)
		if herr != nil {
			pf.err = herr
		} else {
			pf.meta.SHA256 = sum
		}
	}
	if len(pending) >= 4 {
		workers := min(runtime.GOMAXPROCS(0), 8, len(pending))
		perWorkerHashes := max((len(pending)+workers-1)/workers, 1) * (sha256.Size * 2)
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				hw := hashWorkerPool.Get().(*hashWorker)
				arena := stringArena{slabCap: min(perWorkerHashes, 16*1024)}
				defer hashWorkerPool.Put(hw)
				for {
					idx := int(next.Add(1) - 1)
					if idx >= len(pending) {
						return
					}
					processOne(&pending[idx], hw, &arena)
				}
			}()
		}
		wg.Wait()
	} else if len(pending) > 0 {
		hw := hashWorkerPool.Get().(*hashWorker)
		arena := stringArena{slabCap: len(pending) * (sha256.Size * 2)}
		for i := range pending {
			processOne(&pending[i], hw, &arena)
		}
		hashWorkerPool.Put(hw)
	}
	out.Files = make([]protocol.DirSyncFileMeta, 0, len(pending))
	for i := range pending {
		if pending[i].leftOut {
			out.LeftOut = append(out.LeftOut, pending[i].meta.RelPath)
			continue
		}
		if pending[i].err != nil {
			unreadable(pending[i].err)
			continue
		}
		out.Files = append(out.Files, pending[i].meta)
	}
	return out, nil
}

// foldsForm tells that disks here take the composed and the decomposed spelling of an accented letter for the same name, as those of a Mac do whether or not they tell upper from lower case.
const foldsForm = runtime.GOOS == "darwin"

// foldsCase reports whether the disk that holds dir, or would, takes names that differ only in case for the same file. It asks the folder itself, whose parent may be on another disk, and goes up only while that is the same one. The answer is not kept: a disk can tell case apart in some folders only, and another disk can get the number of one that was removed.
func foldsCase(dir string) bool {
	child := ""
	for {
		if folds, known := foldsNames(dir, child); known {
			return folds
		}
		parent := filepath.Dir(dir)
		if parent == dir || !sameDisk(dir, parent) {
			// An empty disk tells nothing, so what is usual on this system has to do.
			return runtime.GOOS == "darwin" || runtime.GOOS == "windows"
		}
		dir, child = parent, filepath.Base(dir)
	}
}

// foldsNames looks up something that is in dir, child or else any entry, in the other case. known is false when nothing there has a letter in its name or can be looked up.
func foldsNames(dir, child string) (folds, known bool) {
	names := []string{child}
	if f, err := os.Open(dir); err == nil {
		more, _ := f.Readdirnames(256)
		_ = f.Close()
		names = append(names, more...)
	}
	for _, name := range names {
		other := strings.Map(func(r rune) rune {
			switch {
			case 'a' <= r && r <= 'z':
				return r - 'a' + 'A'
			case 'A' <= r && r <= 'Z':
				return r - 'A' + 'a'
			}
			return r
		}, name)
		if other == name {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		same, err := os.Lstat(filepath.Join(dir, other))
		if err == nil {
			return os.SameFile(info, same), true
		}
		if errors.Is(err, os.ErrNotExist) {
			return false, true
		}
	}
	return false, false
}

// ReadSyncFiles reads a set of relative paths from req.Dir as base64 payloads for remote pull sync.
func (m *Manager) ReadSyncFiles(req protocol.DirSyncReadRequest) ([]protocol.DirSyncFilePayload, error) {
	root, err := syncRoot(req.Dir)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.DirSyncFilePayload, 0, len(req.Paths))
	for _, rel := range req.Paths {
		full, err := confineSyncPath(root, rel)
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(full)
		if err != nil {
			continue
		}
		data, err := store.ReadFile(full)
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.DirSyncFilePayload{
			RelPath:       filepath.ToSlash(rel),
			Mode:          uint32(fi.Mode().Perm()),
			ContentBase64: base64.StdEncoding.EncodeToString(data),
		})
	}
	return out, nil
}

// ApplySyncBatch applies a batch of deletions and uploaded files safely inside req.Dir. Everything is checked before the first change, which is all that a dry run does, and the deletions go first, as one may be in a file's place.
func (m *Manager) ApplySyncBatch(req protocol.DirSyncApplyRequest) (protocol.DirSyncApplyResponse, error) {
	var resp protocol.DirSyncApplyResponse
	root := filepath.Clean(req.Dir)
	if !filepath.IsAbs(root) {
		return resp, fmt.Errorf("sync directory %q must be an absolute path", req.Dir)
	}
	paths := slices.Clone(req.DeletePaths)
	for _, f := range req.Files {
		paths = append(paths, f.RelPath)
	}
	if err := checkSyncTargets(root, paths); err != nil {
		return resp, err
	}
	contents := make([][]byte, len(req.Files))
	for i, f := range req.Files {
		raw, err := base64.StdEncoding.DecodeString(f.ContentBase64)
		if err != nil {
			return resp, fmt.Errorf("decode %s: %w", f.RelPath, err)
		}
		contents[i] = raw
	}
	if !req.DryRun {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return resp, err
		}
	}
	for _, rel := range req.DeletePaths {
		if !req.DryRun {
			if err := removeSyncFile(root, rel); err != nil {
				return resp, err
			}
		}
		resp.Deleted++
	}
	for i, f := range req.Files {
		if !req.DryRun {
			mode := os.FileMode(f.Mode)
			if mode == 0 {
				mode = 0o644
			}
			if err := writeSyncFile(root, f.RelPath, bytes.NewReader(contents[i]), mode); err != nil {
				return resp, err
			}
		}
		resp.Written++
		resp.Bytes += int64(len(contents[i]))
	}
	return resp, nil
}

const (
	// maxPushFileBytes is the largest file a push moves: as base64 it still fits the 16 MiB a daemon accepts in a message.
	maxPushFileBytes = 11 << 20
	// maxPullFileBytes is the largest file a pull moves: the other daemon closes a connection for which it holds more than protocol.MaxOutboundBufferBytes.
	maxPullFileBytes = 5 << 20
	// pushBatchBytes and pullBatchBytes limit the files sent in one message, unless a single one is larger. In a pull the other daemon sends them, and up to 0.1.1 it gives a message of any size only 15 seconds.
	pushBatchBytes = 4 << 20
	pullBatchBytes = 512 << 10
	// syncBatchTimeout leaves a slow connection time for the largest message.
	syncBatchTimeout = 5 * time.Minute
	// syncCheckPaths is how many paths a message asks about before the first change.
	syncCheckPaths = 2000
)

// transferSync moves files in batches of up to batchBytes from read to apply, once apply has found in dry runs that it can make every change. The deletions go in a request of their own, as older versions of Kaji write a request's files before they delete.
func transferSync(ctx context.Context, batchBytes int, files []protocol.DirSyncFileMeta, deletes []string, read func(ctx context.Context, paths []string) ([]protocol.DirSyncFilePayload, error), apply func(ctx context.Context, req protocol.DirSyncApplyRequest) error) error {
	limited := func(fn func(ctx context.Context) error) error {
		ctx, cancel := context.WithTimeout(ctx, syncBatchTimeout)
		defer cancel()
		return fn(ctx)
	}
	var checks []protocol.DirSyncApplyRequest
	for chunk := range slices.Chunk(files, syncCheckPaths) {
		check := protocol.DirSyncApplyRequest{DryRun: true}
		for _, f := range chunk {
			check.Files = append(check.Files, protocol.DirSyncFilePayload{RelPath: f.RelPath})
		}
		checks = append(checks, check)
	}
	for chunk := range slices.Chunk(deletes, syncCheckPaths) {
		checks = append(checks, protocol.DirSyncApplyRequest{DryRun: true, DeletePaths: chunk})
	}
	for _, check := range checks {
		if err := limited(func(ctx context.Context) error { return apply(ctx, check) }); err != nil {
			return fmt.Errorf("nothing was changed: %w", err)
		}
	}
	for _, paths := range syncBatches(files, batchBytes) {
		var payloads []protocol.DirSyncFilePayload
		err := limited(func(ctx context.Context) (err error) {
			payloads, err = read(ctx, paths)
			return err
		})
		if err != nil {
			return err
		}
		if len(deletes) > 0 {
			if err := limited(func(ctx context.Context) error {
				return apply(ctx, protocol.DirSyncApplyRequest{DeletePaths: deletes})
			}); err != nil {
				return err
			}
			deletes = nil
		}
		if err := limited(func(ctx context.Context) error {
			return apply(ctx, protocol.DirSyncApplyRequest{Files: payloads})
		}); err != nil {
			return err
		}
	}
	if len(deletes) == 0 {
		return nil
	}
	return limited(func(ctx context.Context) error {
		return apply(ctx, protocol.DirSyncApplyRequest{DeletePaths: deletes})
	})
}

// syncBatches splits files into groups of up to limit bytes, which fit a message each.
func syncBatches(files []protocol.DirSyncFileMeta, limit int) [][]string {
	var out [][]string
	size := 0
	for _, f := range files {
		n := base64.StdEncoding.EncodedLen(int(f.Size)) + len(f.RelPath) + 100
		if len(out) == 0 || size+n > limit {
			out = append(out, nil)
			size = 0
		}
		out[len(out)-1] = append(out[len(out)-1], f.RelPath)
		size += n
	}
	return out
}

// sendableSync refuses files of more than limit bytes, which do not fit a message.
func sendableSync(files []protocol.DirSyncFileMeta, direction string, limit int64) error {
	for _, f := range files {
		if f.Size > limit {
			return fmt.Errorf("nothing was changed: %s is %.1f MiB, and a %s takes files of up to %d MiB", f.RelPath, float64(f.Size)/(1<<20), direction, limit>>20)
		}
	}
	return nil
}

func (m *Manager) syncRemoteDirectory(ctx context.Context, req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return protocol.DirectorySyncResult{}, err
	}
	var target *protocol.ConnectedHost
	for i := range hosts {
		if hosts[i].ID == req.TargetHostID || strings.EqualFold(hosts[i].Name, req.TargetHostID) {
			target = &hosts[i]
			break
		}
	}
	if target == nil {
		return protocol.DirectorySyncResult{}, fmt.Errorf("connected host %q not found", req.TargetHostID)
	}
	dialURL := strings.TrimSpace(target.URL)
	if dialURL == "" {
		return protocol.DirectorySyncResult{}, fmt.Errorf("host %q has no URL", target.Name)
	}

	dialCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	remoteCli := client.New(client.Options{
		URL:        dialURL,
		ClientType: protocol.ClientCLI,
		AuthToken:  target.AuthToken,
	}, client.EventHandlers{})
	if err := remoteCli.Connect(dialCtx); err != nil {
		return protocol.DirectorySyncResult{}, fmt.Errorf("dial remote host %q: %w", target.Name, err)
	}
	defer remoteCli.Close()

	res := protocol.DirectorySyncResult{
		DryRun:   req.DryRun,
		Remote:   true,
		HostName: target.Name,
	}

	// SourceDir is always this computer's side and TargetDir the host's, whichever way the files go.
	local, err := m.BuildManifest(req.SourceDir, req.Exclude)
	if err != nil {
		return res, err
	}
	remote, err := remoteCli.DirSyncManifest(ctx, protocol.DirSyncManifestRequest{
		Dir:     req.TargetDir,
		Exclude: req.Exclude,
	})
	if err != nil {
		return res, fmt.Errorf("remote manifest: %w", err)
	}

	if req.Direction == "pull" {
		if !remote.Found && len(remote.Files) == 0 {
			return res, fmt.Errorf("source directory %q not found on %s", req.TargetDir, target.Name)
		}
		if !remote.Found && req.DeleteExtra {
			return res, fmt.Errorf("update Kaji on %s to delete files in a pull: its version does not report files it could not read", target.Name)
		}
		if err := readableSource(remote); err != nil {
			return res, err
		}
		toFetch, toDelete, err := planSync(remote, local, req.DeleteExtra, &res)
		if err == nil {
			err = sendableSync(toFetch, "pull", maxPullFileBytes)
		}
		if err != nil || req.DryRun {
			return res, err
		}
		return res, transferSync(ctx, pullBatchBytes, toFetch, toDelete, func(ctx context.Context, paths []string) ([]protocol.DirSyncFilePayload, error) {
			read, err := remoteCli.DirSyncRead(ctx, protocol.DirSyncReadRequest{Dir: req.TargetDir, Paths: paths})
			if err != nil {
				return nil, fmt.Errorf("remote read: %w", err)
			}
			return read.Files, nil
		}, func(_ context.Context, batch protocol.DirSyncApplyRequest) error {
			batch.Dir = req.SourceDir
			_, err := m.ApplySyncBatch(batch)
			return err
		})
	}

	if !local.Found {
		return res, fmt.Errorf("source directory %q not found", req.SourceDir)
	}
	if err := readableSource(local); err != nil {
		return res, err
	}
	toSend, toDelete, err := planSync(local, remote, req.DeleteExtra, &res)
	if err == nil {
		err = sendableSync(toSend, "push", maxPushFileBytes)
	}
	if err != nil || req.DryRun {
		return res, err
	}
	return res, transferSync(ctx, pushBatchBytes, toSend, toDelete, func(_ context.Context, paths []string) ([]protocol.DirSyncFilePayload, error) {
		return m.ReadSyncFiles(protocol.DirSyncReadRequest{Dir: req.SourceDir, Paths: paths})
	}, func(ctx context.Context, batch protocol.DirSyncApplyRequest) error {
		batch.Dir = req.TargetDir
		_, err := remoteCli.DirSyncApply(ctx, batch)
		return err
	})
}

func confineSyncPath(root, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || !filepath.IsLocal(clean) {
		return "", fmt.Errorf("sync path %q escapes directory root", rel)
	}
	return filepath.Join(root, clean), nil
}

// syncTargetPath returns where rel is below root. It refuses a path that goes through a link or special file, behind which a change would reach something outside root, and Kaji's own database.
func syncTargetPath(root, rel string) (string, error) {
	return syncTargetPathCached(root, rel, nil)
}

func syncTargetPathCached(root, rel string, safeDirs map[string]bool) (string, error) {
	full, err := confineSyncPath(root, rel)
	if err != nil {
		return "", err
	}
	at := root
	for part := range strings.SplitSeq(full[len(root):], string(filepath.Separator)) {
		if part == "" {
			continue
		}
		at = filepath.Join(at, part)
		if safeDirs != nil && safeDirs[at] {
			continue
		}
		info, err := os.Lstat(at)
		if err != nil {
			// What is not there cannot lead elsewhere; any other failure repeats when the path is used.
			break
		}
		if at != root && !info.IsDir() && !info.Mode().IsRegular() {
			return "", fmt.Errorf("sync path %q goes through a link or special file in the target", rel)
		}
		if safeDirs != nil && info.IsDir() {
			safeDirs[at] = true
		}
	}
	if store.OwnFile(full) {
		return "", fmt.Errorf("%s: %w", rel, store.ErrOwnFile)
	}
	return full, nil
}

// checkSyncTargets checks that the paths below root can be written or deleted. It creates and removes a file in each folder that would change, or in the one a new folder goes into, as permissions alone do not tell on every system.
func checkSyncTargets(root string, paths []string) error {
	checked := make(map[string]bool, min(len(paths), 64))
	safeDirs := make(map[string]bool, min(len(paths), 64))
	for _, rel := range paths {
		full, err := syncTargetPathCached(root, rel, safeDirs)
		if err != nil {
			return err
		}
		dir := filepath.Dir(full)
		for !checked[dir] {
			checked[dir] = true
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				// The top of a disk is its own parent, which ends the loop.
				dir = filepath.Dir(dir)
				continue
			}
			probe, err := os.CreateTemp(dir, ".kaji-sync-*")
			if err != nil {
				return fmt.Errorf("%s cannot be written: %w", rel, err)
			}
			if err := errors.Join(probe.Close(), os.Remove(probe.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// removeSyncFile deletes the file rel below root and the folders that this leaves empty.
func removeSyncFile(root, rel string) error {
	path, err := syncTargetPath(root, rel)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for dir := filepath.Dir(path); dir != root && os.Remove(dir) == nil; dir = filepath.Dir(dir) {
	}
	return nil
}

// writeSyncFile writes the file rel below root, in place of a folder that holds no files if there is one. A file that is there is replaced as a whole, even a read-only one, and keeps its mode unless that keeps its owner from reading it.
func writeSyncFile(root, rel string, content io.Reader, mode os.FileMode) error {
	path, err := syncTargetPath(root, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	old, err := os.Lstat(path)
	exists := err == nil && !old.IsDir()
	if err == nil && old.IsDir() {
		if err := removeEmptyFolders(path); err != nil {
			return err
		}
	}
	tmp := filepath.Join(filepath.Dir(path), ".kaji-sync-"+uuid.NewString())
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, content)
	err = errors.Join(err, out.Close())
	if err == nil && exists && old.Mode().Perm()&0o400 != 0 {
		err = os.Chmod(tmp, old.Mode().Perm())
	}
	if err == nil && exists && runtime.GOOS == "windows" {
		// Windows does not move a file over a read-only one.
		err = os.Chmod(path, 0o600)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func removeEmptyFolders(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			if err := removeEmptyFolders(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return os.Remove(dir)
}

type hashWorker struct {
	h      hash.Hash
	buf    []byte
	digest [sha256.Size]byte
	hexBuf [sha256.Size * 2]byte
}

var hashWorkerPool = sync.Pool{
	New: func() any {
		return &hashWorker{
			h:   sha256.New(),
			buf: make([]byte, 32*1024),
		}
	},
}

func fileSHA256(path string) (string, error) {
	w := hashWorkerPool.Get().(*hashWorker)
	defer hashWorkerPool.Put(w)
	return fileSHA256With(path, w, nil)
}

func fileSHA256With(path string, w *hashWorker, arena *stringArena) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	w.h.Reset()
	// Read directly into the pooled buffer: io.CopyBuffer invokes os.File.WriteTo,
	// which ignores buf and allocates a fresh 32 KiB buffer per file.
	for {
		n, rerr := f.Read(w.buf)
		if n > 0 {
			_, _ = w.h.Write(w.buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	w.h.Sum(w.digest[:0])
	hex.Encode(w.hexBuf[:], w.digest[:])
	if arena != nil {
		return arena.intern(w.hexBuf[:]), nil
	}
	return string(w.hexBuf[:]), nil
}

func copySyncFile(src, root, rel string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeSyncFile(root, rel, in, mode)
}

// --- Push Notification Devices & Dispatch ---

func (m *Manager) invalidatePushDevices() {
	m.pushMu.Lock()
	m.pushLoaded = false
	m.pushDevices = nil
	m.pushMu.Unlock()
}

func (m *Manager) listPushDevicesCached() ([]protocol.PushDevice, error) {
	m.pushMu.RLock()
	if m.pushLoaded {
		devs := m.pushDevices
		m.pushMu.RUnlock()
		return devs, nil
	}
	m.pushMu.RUnlock()
	devs, err := m.store.ListPushDevices()
	if err != nil {
		return nil, err
	}
	m.pushMu.Lock()
	m.pushDevices = devs
	m.pushLoaded = true
	m.pushMu.Unlock()
	return devs, nil
}

func (m *Manager) RegisterPushDevice(d protocol.PushDevice) (protocol.PushDevice, error) {
	if strings.TrimSpace(d.Token) == "" {
		return protocol.PushDevice{}, errors.New("push token is required")
	}
	if d.Platform == "" {
		d.Platform = "webhook"
	}
	saved, err := m.store.SavePushDevice(d)
	if err == nil {
		m.invalidatePushDevices()
	}
	return saved, err
}

func (m *Manager) UnregisterPushDevice(token string) error {
	err := m.store.DeletePushDevice(token)
	if err == nil {
		m.invalidatePushDevices()
	}
	return err
}

func (m *Manager) ListPushDevices() ([]protocol.PushDevice, error) {
	devs, err := m.listPushDevicesCached()
	if err != nil {
		return nil, err
	}
	return slices.Clone(devs), nil
}

// SendPushNotification delivers a push alert to all registered Expo or webhook devices.
func (m *Manager) SendPushNotification(ctx context.Context, title, body string, data map[string]any) (int, error) {
	return m.sendPush(ctx, pushMessage{title: title, body: body, data: data}, nil)
}

// SendAttentionPush delivers an attention push to the registered devices whose notification preferences accept this kind of event. A notification with an action carries it in its data and names the category that shows its buttons, for the mobile app.
func (m *Manager) SendAttentionPush(ctx context.Context, n protocol.AttentionNotification, kind protocol.NotificationKind) (int, error) {
	msg := pushMessage{title: n.Title, body: n.Body, data: n.Data}
	if n.Action != nil {
		data := make(map[string]any, len(n.Data)+1)
		for k, v := range n.Data {
			data[k] = v
		}
		data["action"] = n.Action
		msg.data = data
		msg.categoryID = protocol.NotificationActionCategory(n.Action.Kind)
	}
	return m.sendPush(ctx, msg, &kind)
}

// SendDismissPush tells every registered device to remove the notification it shows as notificationID, with a data-only message: the attention behind it was answered or read on another client.
func (m *Manager) SendDismissPush(ctx context.Context, notificationID string, data map[string]any) (int, error) {
	payload := make(map[string]any, len(data)+2)
	for k, v := range data {
		payload[k] = v
	}
	payload["type"] = "dismiss"
	payload["notificationId"] = notificationID
	return m.sendPush(ctx, pushMessage{data: payload, dismiss: true}, nil)
}

// HasAttentionPushTarget reports whether any registered device can receive this kind of attention push.
func (m *Manager) HasAttentionPushTarget(kind protocol.NotificationKind) bool {
	devices, err := m.listPushDevicesCached()
	if err != nil {
		return false
	}
	for _, dev := range devices {
		if acceptsPush(dev, kind) {
			return true
		}
	}
	return false
}

func isExpoToken(token string) bool {
	return strings.HasPrefix(token, "ExponentPushToken[") || strings.HasPrefix(token, "ExpoPushToken[")
}

// acceptsPush reports whether the device has a delivery route (Expo token or webhook URL) and its preferences take the event.
func acceptsPush(dev protocol.PushDevice, kind protocol.NotificationKind) bool {
	if !isExpoToken(dev.Token) && dev.EndpointURL == "" {
		return false
	}
	prefs := protocol.DefaultNotificationPreferences()
	if dev.Preferences != nil {
		prefs = *dev.Preferences
	}
	return prefs.ShouldDeliver(kind)
}

// pushMessage is one push: an alert, or with dismiss a data-only message that shows nothing.
type pushMessage struct {
	title, body string
	data        map[string]any
	categoryID  string
	dismiss     bool
}

type expoDismissRequest struct {
	To               string         `json:"to"`
	Data             map[string]any `json:"data"`
	Priority         string         `json:"priority"`
	ContentAvailable bool           `json:"_contentAvailable"`
}

type expoAlertRequest struct {
	To         string         `json:"to"`
	Title      string         `json:"title"`
	Body       string         `json:"body"`
	Sound      string         `json:"sound"`
	Priority   string         `json:"priority"`
	Data       map[string]any `json:"data"`
	CategoryID string         `json:"categoryId,omitempty"`
}

type webhookDismissRequest struct {
	Token string         `json:"token"`
	Type  string         `json:"type"`
	Data  map[string]any `json:"data"`
}

type webhookAlertRequest struct {
	Token      string         `json:"token"`
	Title      string         `json:"title"`
	Body       string         `json:"body"`
	Data       map[string]any `json:"data"`
	CategoryID string         `json:"categoryId,omitempty"`
}

// expoPayload is msg as an Expo push request for token. A dismissal carries no title, body or sound, so it reaches the app silently in the background.
func expoPayload(token string, msg pushMessage) map[string]any {
	if msg.dismiss {
		return map[string]any{
			"to":                token,
			"data":              msg.data,
			"priority":          "normal",
			"_contentAvailable": true,
		}
	}
	payload := map[string]any{
		"to":       token,
		"title":    msg.title,
		"body":     msg.body,
		"sound":    "default",
		"priority": "high",
		"data":     msg.data,
	}
	if msg.categoryID != "" {
		payload["categoryId"] = msg.categoryID
	}
	return payload
}

// webhookPayload is msg as a webhook device's request body.
func webhookPayload(token string, msg pushMessage) map[string]any {
	if msg.dismiss {
		return map[string]any{"token": token, "type": "dismiss", "data": msg.data}
	}
	payload := map[string]any{
		"token": token,
		"title": msg.title,
		"body":  msg.body,
		"data":  msg.data,
	}
	if msg.categoryID != "" {
		payload["categoryId"] = msg.categoryID
	}
	return payload
}

func expoWirePayload(token string, msg pushMessage) any {
	if msg.dismiss {
		return expoDismissRequest{
			To:               token,
			Data:             msg.data,
			Priority:         "normal",
			ContentAvailable: true,
		}
	}
	return expoAlertRequest{
		To:         token,
		Title:      msg.title,
		Body:       msg.body,
		Sound:      "default",
		Priority:   "high",
		Data:       msg.data,
		CategoryID: msg.categoryID,
	}
}

func webhookWirePayload(token string, msg pushMessage) any {
	if msg.dismiss {
		return webhookDismissRequest{Token: token, Type: "dismiss", Data: msg.data}
	}
	return webhookAlertRequest{
		Token:      token,
		Title:      msg.title,
		Body:       msg.body,
		Data:       msg.data,
		CategoryID: msg.categoryID,
	}
}

var (
	expoPushURL = func() *url.URL {
		u, err := url.Parse("https://exp.host/--/api/v2/push/send")
		if err != nil {
			panic(err)
		}
		return u
	}()
	jsonContentTypeVal = []string{"application/json"}
)

func buildPushBodyTemplate(isExpo bool, msg pushMessage) (prefix, suffix []byte, ok bool) {
	var sample []byte
	var err error
	const sentinel = "__KAJI_PUSH_TOKEN_SENTINEL__"
	if isExpo {
		sample, err = json.Marshal(expoWirePayload(sentinel, msg))
	} else {
		sample, err = json.Marshal(webhookWirePayload(sentinel, msg))
	}
	if err != nil {
		return nil, nil, false
	}
	idx := bytes.Index(sample, []byte(`"`+sentinel+`"`))
	if idx < 0 {
		return nil, nil, false
	}
	return sample[:idx], sample[idx+len(sentinel)+2:], true
}

func marshalPushToken(dst []byte, token string) ([]byte, error) {
	simple := true
	for i := 0; i < len(token); i++ {
		c := token[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			simple = false
			break
		}
	}
	if simple {
		dst = append(dst, '"')
		dst = append(dst, token...)
		dst = append(dst, '"')
		return dst, nil
	}
	b, err := json.Marshal(token)
	if err != nil {
		return nil, err
	}
	return append(dst, b...), nil
}

// expoTicket is the part of Expo's answer to a push that says whether it took the message; the status code is 200 either way.
type expoTicket struct {
	Data struct {
		Status  string `json:"status"`
		Details struct {
			Error string `json:"error"`
		} `json:"details"`
	} `json:"data"`
}

// maxExpoAnswer bounds what is read of the answer to one push.
const maxExpoAnswer = 64 << 10

// tookExpoPush reads Expo's answer to a push to token. A token it no longer knows, as after the app was removed, never works again and is forgotten.
func (m *Manager) tookExpoPush(answer io.Reader, token string) bool {
	var ticket expoTicket
	if err := json.NewDecoder(io.LimitReader(answer, maxExpoAnswer)).Decode(&ticket); err != nil || ticket.Data.Status != "error" {
		return true
	}
	if ticket.Data.Details.Error == "DeviceNotRegistered" {
		if err := m.UnregisterPushDevice(token); err != nil {
			log.Printf("push: forget a device that is no longer registered: %v", err)
		}
	}
	return false
}

func (m *Manager) sendPush(ctx context.Context, msg pushMessage, kind *protocol.NotificationKind) (int, error) {
	devices, err := m.listPushDevicesCached()
	if err != nil {
		return 0, err
	}
	type delivery struct {
		rawURL string
		parsed *url.URL
		token  string
		isExpo bool
	}
	deliveries := make([]delivery, 0, len(devices))
	var parsedURLs map[string]*url.URL
	hasExpo := false
	hasWebhook := false
	for _, dev := range devices {
		if kind != nil && !acceptsPush(dev, *kind) {
			continue
		}
		switch {
		case isExpoToken(dev.Token):
			hasExpo = true
			deliveries = append(deliveries, delivery{
				parsed: expoPushURL,
				token:  dev.Token,
				isExpo: true,
			})
		case dev.EndpointURL != "":
			hasWebhook = true
			var u *url.URL
			if parsedURLs != nil {
				u = parsedURLs[dev.EndpointURL]
			}
			if u == nil {
				var perr error
				u, perr = url.Parse(dev.EndpointURL)
				if perr != nil {
					continue
				}
				if len(devices) > 1 {
					if parsedURLs == nil {
						parsedURLs = make(map[string]*url.URL, 4)
					}
					parsedURLs[dev.EndpointURL] = u
				}
			}
			deliveries = append(deliveries, delivery{
				rawURL: dev.EndpointURL,
				parsed: u,
				token:  dev.Token,
			})
		}
	}
	if len(deliveries) == 0 {
		return 0, nil
	}
	var expoPref, expoSuff []byte
	var expoTmplOK bool
	if hasExpo {
		expoPref, expoSuff, expoTmplOK = buildPushBodyTemplate(true, msg)
	}
	var hookPref, hookSuff []byte
	var hookTmplOK bool
	if hasWebhook {
		hookPref, hookSuff, hookTmplOK = buildPushBodyTemplate(false, msg)
	}
	sendOne := func(d delivery, bodyBuf []byte, rdr *bytes.Reader, hdr http.Header) ([]byte, bool) {
		var body []byte
		if d.isExpo && expoTmplOK {
			body = append(bodyBuf[:0], expoPref...)
			var err error
			body, err = marshalPushToken(body, d.token)
			if err != nil {
				return bodyBuf, false
			}
			body = append(body, expoSuff...)
		} else if !d.isExpo && hookTmplOK {
			body = append(bodyBuf[:0], hookPref...)
			var err error
			body, err = marshalPushToken(body, d.token)
			if err != nil {
				return bodyBuf, false
			}
			body = append(body, hookSuff...)
		} else {
			var payload any
			if d.isExpo {
				payload = expoWirePayload(d.token, msg)
			} else {
				payload = webhookWirePayload(d.token, msg)
			}
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				return bodyBuf, false
			}
		}
		rdr.Reset(body)
		req := (&http.Request{
			Method:        http.MethodPost,
			URL:           d.parsed,
			Proto:         "HTTP/1.1",
			ProtoMajor:    1,
			ProtoMinor:    1,
			Header:        hdr,
			Body:          io.NopCloser(rdr),
			ContentLength: int64(len(body)),
			Host:          d.parsed.Host,
		}).WithContext(ctx)
		resp, err := m.httpCli.Do(req)
		if err != nil {
			return body, false
		}
		sent := resp.StatusCode >= 200 && resp.StatusCode < 300
		if sent && d.isExpo {
			sent = m.tookExpoPush(resp.Body, d.token)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return body, sent
	}
	if len(deliveries) == 1 {
		var rdr bytes.Reader
		hdr := http.Header{"Content-Type": jsonContentTypeVal}
		if _, ok := sendOne(deliveries[0], nil, &rdr, hdr); ok {
			return 1, nil
		}
		return 0, nil
	}
	const maxConcurrentPush = 16
	workers := min(len(deliveries), maxConcurrentPush)
	var (
		nextIdx atomic.Int32
		sent    atomic.Int64
		wg      sync.WaitGroup
	)
	runWorker := func() {
		var rdr bytes.Reader
		hdr := http.Header{"Content-Type": jsonContentTypeVal}
		bodyBuf := make([]byte, 0, 256)
		for {
			idx := int(nextIdx.Add(1) - 1)
			if idx >= len(deliveries) {
				return
			}
			var ok bool
			bodyBuf, ok = sendOne(deliveries[idx], bodyBuf, &rdr, hdr)
			if ok {
				sent.Add(1)
			}
		}
	}
	wg.Add(workers - 1)
	for w := 1; w < workers; w++ {
		go func() {
			defer wg.Done()
			runWorker()
		}()
	}
	runWorker()
	wg.Wait()
	return int(sent.Load()), nil
}
