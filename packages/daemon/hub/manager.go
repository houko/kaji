//go:build !js

package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Manager manages Connected Hosts (Hub federation), Directory Sync, and Push Notification delivery.
type Manager struct {
	store   *store.Store
	httpCli *http.Client
}

func NewManager(st *store.Store) *Manager {
	return &Manager{
		store:   st,
		httpCli: &http.Client{Timeout: 6 * time.Second},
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
	if strings.TrimSpace(h.ID) == "" {
		h.ID = "host-" + uuid.NewString()[:8]
	}
	if strings.TrimSpace(h.Name) == "" {
		h.Name = anytls.Redact(h.URL)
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

// ProbeHosts checks `/health` across all registered hosts and updates their online/offline status and latency.
func (m *Manager) ProbeHosts(ctx context.Context) ([]protocol.ConnectedHost, error) {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return nil, err
	}
	for i := range hosts {
		healthURL := wsToHealthURL(hosts[i].URL)
		httpCli := m.httpCli
		if strings.HasPrefix(strings.TrimSpace(hosts[i].URL), "ssh://") {
			// SSH hosts answer /health on the remote loopback, reached through `ssh -W`.
			t, err := sshtunnel.ParseURI(hosts[i].URL)
			if err != nil {
				continue
			}
			hc, base, err := client.SSHHTTPClient(t)
			if err != nil {
				continue
			}
			hc.Timeout = 15 * time.Second
			httpCli, healthURL = hc, base+"/health"
		} else if anytls.IsURI(hosts[i].URL) {
			t, err := anytls.ParseURI(hosts[i].URL)
			if err != nil {
				continue
			}
			hc, base, err := client.AnyTLSHTTPClient(t)
			if err != nil {
				continue
			}
			hc.Timeout = 15 * time.Second
			httpCli, healthURL = hc, base+"/health"
		}
		if healthURL == "" {
			continue
		}
		start := time.Now()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if hosts[i].AuthToken != "" {
			req.Header.Set("X-Kaji-Token", hosts[i].AuthToken)
		}
		resp, err := httpCli.Do(req)
		if err != nil {
			hosts[i].Status = "offline"
			hosts[i], _ = m.store.SaveConnectedHost(hosts[i])
			continue
		}
		var info struct {
			Status   string `json:"status"`
			ServerID string `json:"serverId"`
			Version  string `json:"version"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&info)
		_ = resp.Body.Close()
		hosts[i].LatencyMs = time.Since(start).Milliseconds()
		if resp.StatusCode == http.StatusOK {
			now := time.Now().UTC()
			hosts[i].Status = "online"
			hosts[i].ServerID = info.ServerID
			hosts[i].Version = info.Version
			hosts[i].LastSeenAt = &now
		} else {
			hosts[i].Status = "offline"
		}
		hosts[i], _ = m.store.SaveConnectedHost(hosts[i])
	}
	return hosts, nil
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

// planSync compares two manifests by content and records in res what makes the target equal the source. It returns the files to copy and, with deleteExtra, the target's files to delete. Those have to go first: one that became a folder, or that the target's disk takes for the same file under another spelling, is in the place of a copy.
func planSync(from, to protocol.DirSyncManifestResponse, deleteExtra bool, res *protocol.DirectorySyncResult) (toCopy []protocol.DirSyncFileMeta, toDelete []string, err error) {
	res.TargetReadError = to.ReadError
	// place is what tells one path from another on the target's disk.
	place := func(p string) string { return p }
	switch {
	case to.FoldsForm && to.FoldsCase:
		// The Mac's disks also take ß for ss.
		fold := cases.Fold()
		place = func(p string) string { return norm.NFD.String(fold.String(norm.NFD.String(p))) }
	case to.FoldsForm:
		place = norm.NFD.String
	case to.FoldsCase:
		place = strings.ToLower
	}
	places := func(paths []string) map[string]bool {
		out := make(map[string]bool, len(paths))
		for _, p := range paths {
			out[place(p)] = true
		}
		return out
	}
	within := func(set map[string]bool, p string) bool {
		p = place(p)
		return set[p] || slices.ContainsFunc(foldersAbove(p), func(dir string) bool { return set[dir] })
	}
	sourceLeftOut, targetLeftOut := places(from.LeftOut), places(to.LeftOut)

	target := make(map[string]protocol.DirSyncFileMeta, len(to.Files))
	// folders tells which of the target's folders hold something that sync leaves out, and so cannot make way for a file.
	folders := map[string]bool{}
	for _, f := range to.Files {
		target[place(f.RelPath)] = f
		for _, dir := range foldersAbove(place(f.RelPath)) {
			folders[dir] = false
		}
	}
	for _, p := range to.LeftOut {
		for _, dir := range foldersAbove(place(p)) {
			folders[dir] = true
		}
	}

	// kept gives the target's spelling of the folders that a sync leaves there, because something in them stays.
	kept := map[string]string{}
	keepAbove := func(p string) {
		for _, dir := range foldersAbove(p) {
			kept[place(dir)] = dir
		}
	}
	for _, p := range to.LeftOut {
		keepAbove(p)
	}
	for _, f := range to.Files {
		if within(sourceLeftOut, f.RelPath) {
			keepAbove(f.RelPath)
		}
	}
	// inTarget is the path under which the target lists the source file p once it has it.
	inTarget := func(p string) string {
		for _, dir := range foldersAbove(p) {
			if spelled, ok := kept[place(dir)]; ok {
				return spelled + p[len(dir):]
			}
		}
		return p
	}

	// Of source files that would share a place, the one the target has already gets it.
	source := make(map[string]bool, len(from.Files))
	owner := make(map[string]string, len(from.Files))
	for _, f := range from.Files {
		source[inTarget(f.RelPath)] = true
		if at := place(f.RelPath); owner[at] == "" || target[at].RelPath == inTarget(f.RelPath) {
			owner[at] = f.RelPath
		}
	}

	for _, f := range from.Files {
		at := place(f.RelPath)
		above := foldersAbove(at)
		if owner[at] != f.RelPath || within(targetLeftOut, f.RelPath) || slices.ContainsFunc(above, func(dir string) bool { return owner[dir] != "" }) {
			res.LeftOut = append(res.LeftOut, f.RelPath)
			continue
		}
		if keeps, isFolder := folders[at]; keeps {
			return nil, nil, fmt.Errorf("nothing was changed: %s is a file in the source, but in the target a folder with links or other entries that sync leaves alone", f.RelPath)
		} else if isFolder && !deleteExtra {
			return nil, nil, fmt.Errorf("nothing was changed: %s is a file in the source and a folder in the target, which only a sync that deletes extra files can replace", f.RelPath)
		}
		if i := slices.IndexFunc(above, func(dir string) bool { _, isFile := target[dir]; return isFile }); i >= 0 && !deleteExtra {
			return nil, nil, fmt.Errorf("nothing was changed: %s is a folder in the source and a file in the target, which only a sync that deletes extra files can replace", target[above[i]].RelPath)
		}
		old, exists := target[at]
		if deleteExtra && old.RelPath != inTarget(f.RelPath) {
			// The other spelling is deleted.
			exists = false
		}
		if exists && old.SHA256 == f.SHA256 {
			res.Skipped++
			continue
		}
		toCopy = append(toCopy, f)
		res.Bytes += f.Size
		if exists {
			res.Updated = append(res.Updated, f.RelPath)
		} else {
			res.Copied = append(res.Copied, f.RelPath)
		}
	}
	if deleteExtra {
		for _, f := range to.Files {
			if !source[f.RelPath] && !within(sourceLeftOut, f.RelPath) {
				toDelete = append(toDelete, f.RelPath)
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
	excludes := append([]string{".git", "node_modules", ".nsgo"}, extraExcludes...)
	unreadable := func(err error) {
		// A file that vanished during the scan is gone, not unreadable.
		if out.ReadError == "" && !errors.Is(err, os.ErrNotExist) {
			out.ReadError = err.Error()
		}
	}
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, werr error) error {
		if p == root {
			return werr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if slices.Contains(excludes, d.Name()) || slices.Contains(excludes, rel) {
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
		rel = filepath.ToSlash(rel)
		if !info.Mode().IsRegular() || store.OwnFile(p) {
			out.LeftOut = append(out.LeftOut, rel)
			return nil
		}
		hash, err := fileSHA256(p)
		if err != nil {
			unreadable(err)
			return nil
		}
		out.Files = append(out.Files, protocol.DirSyncFileMeta{
			RelPath: rel,
			Size:    info.Size(),
			SHA256:  hash,
			Mode:    uint32(info.Mode().Perm()),
			ModTime: info.ModTime().Unix(),
		})
		return nil
	})
	return out, err
}

// foldsForm tells that disks here take the composed and the decomposed spelling of an accented letter for the same name, as those of a Mac do whether or not they tell upper from lower case.
const foldsForm = runtime.GOOS == "darwin"

// foldsCase reports whether the disk that holds dir, or would, takes names that differ only in case for the same file. It asks the folder itself, whose parent may be on another disk, and goes up only while that is the same one.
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
	full, err := confineSyncPath(root, rel)
	if err != nil {
		return "", err
	}
	at := root
	for part := range strings.SplitSeq(full[len(root):], string(filepath.Separator)) {
		at = filepath.Join(at, part)
		info, err := os.Lstat(at)
		if err != nil {
			// What is not there cannot lead elsewhere; any other failure repeats when the path is used.
			break
		}
		if at != root && !info.IsDir() && !info.Mode().IsRegular() {
			return "", fmt.Errorf("sync path %q goes through a link or special file in the target", rel)
		}
	}
	if store.OwnFile(full) {
		return "", fmt.Errorf("%s: %w", rel, store.ErrOwnFile)
	}
	return full, nil
}

// checkSyncTargets checks that the paths below root can be written or deleted. It creates and removes a file in each folder that would change, or in the one a new folder goes into, as permissions alone do not tell on every system.
func checkSyncTargets(root string, paths []string) error {
	checked := map[string]bool{}
	for _, rel := range paths {
		full, err := syncTargetPath(root, rel)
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

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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

func (m *Manager) RegisterPushDevice(d protocol.PushDevice) (protocol.PushDevice, error) {
	if strings.TrimSpace(d.Token) == "" {
		return protocol.PushDevice{}, errors.New("push token is required")
	}
	if d.Platform == "" {
		d.Platform = "webhook"
	}
	return m.store.SavePushDevice(d)
}

func (m *Manager) UnregisterPushDevice(token string) error {
	return m.store.DeletePushDevice(token)
}

func (m *Manager) ListPushDevices() ([]protocol.PushDevice, error) {
	return m.store.ListPushDevices()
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
	devices, err := m.store.ListPushDevices()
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

func (m *Manager) sendPush(ctx context.Context, msg pushMessage, kind *protocol.NotificationKind) (int, error) {
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, dev := range devices {
		if kind != nil && !acceptsPush(dev, *kind) {
			continue
		}
		var targetURL string
		var payload any
		switch {
		case isExpoToken(dev.Token):
			targetURL = "https://exp.host/--/api/v2/push/send"
			payload = expoPayload(dev.Token, msg)
		case dev.EndpointURL != "":
			targetURL = dev.EndpointURL
			payload = webhookPayload(dev.Token, msg)
		default:
			continue
		}
		b, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(b))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := m.httpCli.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				sent++
			}
		}
	}
	return sent, nil
}
