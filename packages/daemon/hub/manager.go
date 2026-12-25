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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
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
	if strings.TrimSpace(h.URL) == "" {
		return protocol.ConnectedHost{}, errors.New("host url is required")
	}
	if strings.TrimSpace(h.ID) == "" {
		h.ID = "host-" + uuid.NewString()[:8]
	}
	if strings.TrimSpace(h.Name) == "" {
		h.Name = h.URL
	}
	if h.Status == "" {
		h.Status = "unknown"
	}
	return m.store.SaveConnectedHost(h)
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
	to, err := scanSyncDir(dst, req.Exclude, true)
	if err != nil {
		return res, err
	}
	toCopy, toDelete := planSync(from, to, req.DeleteExtra, &res)
	if req.DryRun {
		return res, nil
	}
	for _, f := range toCopy {
		rel := filepath.FromSlash(f.RelPath)
		if err := copySyncFile(filepath.Join(src, rel), filepath.Join(dst, rel), os.FileMode(f.Mode)); err != nil {
			return res, err
		}
	}
	for _, rel := range toDelete {
		if err := removeSyncFile(filepath.Join(dst, filepath.FromSlash(rel))); err != nil {
			return res, err
		}
	}
	return res, nil
}

// planSync compares two manifests by content and records in res what makes the target equal the source. It returns the files to copy and, with deleteExtra, the target's files to delete.
func planSync(from, to protocol.DirSyncManifestResponse, deleteExtra bool, res *protocol.DirectorySyncResult) (toCopy []protocol.DirSyncFileMeta, toDelete []string) {
	target := make(map[string]string, len(to.Files))
	for _, f := range to.Files {
		target[f.RelPath] = f.SHA256
	}
	source := make(map[string]bool, len(from.Files))
	for _, f := range from.Files {
		source[f.RelPath] = true
		hash, exists := target[f.RelPath]
		if exists && hash == f.SHA256 {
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
	if !deleteExtra {
		return toCopy, nil
	}
	for _, f := range to.Files {
		leftOut := slices.ContainsFunc(from.LeftOut, func(p string) bool { return f.RelPath == p || strings.HasPrefix(f.RelPath, p+"/") })
		if !source[f.RelPath] && !leftOut {
			toDelete = append(toDelete, f.RelPath)
		}
	}
	res.Deleted = toDelete
	return toCopy, toDelete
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

// scanSyncDir lists the files of dir with their hashes. A directory that does not exist is an empty manifest without Found. With followLinks a link to a file counts as that file; any other link or special file is left out.
func scanSyncDir(dir string, extraExcludes []string, followLinks bool) (protocol.DirSyncManifestResponse, error) {
	var out protocol.DirSyncManifestResponse
	root, err := syncRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Found = true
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
		if !info.Mode().IsRegular() {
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
		data, err := os.ReadFile(full)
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

// ApplySyncBatch applies a batch of uploaded files and deletions safely inside req.Dir.
func (m *Manager) ApplySyncBatch(req protocol.DirSyncApplyRequest) (protocol.DirSyncApplyResponse, error) {
	root := filepath.Clean(req.Dir)
	if !filepath.IsAbs(root) {
		return protocol.DirSyncApplyResponse{}, fmt.Errorf("sync directory %q must be an absolute path", req.Dir)
	}
	if !req.DryRun {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return protocol.DirSyncApplyResponse{}, err
		}
	}
	var resp protocol.DirSyncApplyResponse
	for _, f := range req.Files {
		full, err := confineSyncPath(root, f.RelPath)
		if err != nil {
			return resp, err
		}
		raw, err := base64.StdEncoding.DecodeString(f.ContentBase64)
		if err != nil {
			return resp, fmt.Errorf("decode %s: %w", f.RelPath, err)
		}
		if !req.DryRun {
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return resp, err
			}
			mode := os.FileMode(f.Mode)
			if mode == 0 {
				mode = 0o644
			}
			if err := os.WriteFile(full, raw, mode); err != nil {
				return resp, err
			}
		}
		resp.Written++
		resp.Bytes += int64(len(raw))
	}
	for _, rel := range req.DeletePaths {
		full, err := confineSyncPath(root, rel)
		if err != nil {
			return resp, err
		}
		if !req.DryRun {
			if err := removeSyncFile(full); err != nil {
				return resp, err
			}
		}
		resp.Deleted++
	}
	return resp, nil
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

	syncCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	remoteCli := client.New(client.Options{
		URL:        dialURL,
		ClientType: protocol.ClientCLI,
		AuthToken:  target.AuthToken,
	}, client.EventHandlers{})
	if err := remoteCli.Connect(syncCtx); err != nil {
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
	remote, err := remoteCli.DirSyncManifest(syncCtx, protocol.DirSyncManifestRequest{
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
		toFetch, toDelete := planSync(remote, local, req.DeleteExtra, &res)
		if req.DryRun || (len(toFetch) == 0 && len(toDelete) == 0) {
			return res, nil
		}
		var pulled []protocol.DirSyncFilePayload
		if len(toFetch) > 0 {
			readResp, err := remoteCli.DirSyncRead(syncCtx, protocol.DirSyncReadRequest{
				Dir:   req.TargetDir,
				Paths: relPaths(toFetch),
			})
			if err != nil {
				return res, fmt.Errorf("remote read: %w", err)
			}
			pulled = readResp.Files
		}
		_, err = m.ApplySyncBatch(protocol.DirSyncApplyRequest{Dir: req.SourceDir, Files: pulled, DeletePaths: toDelete})
		return res, err
	}

	if !local.Found {
		return res, fmt.Errorf("source directory %q not found", req.SourceDir)
	}
	if err := readableSource(local); err != nil {
		return res, err
	}
	toSend, toDelete := planSync(local, remote, req.DeleteExtra, &res)
	if req.DryRun || (len(toSend) == 0 && len(toDelete) == 0) {
		return res, nil
	}
	payloads, err := m.ReadSyncFiles(protocol.DirSyncReadRequest{
		Dir:   req.SourceDir,
		Paths: relPaths(toSend),
	})
	if err != nil {
		return res, err
	}
	_, err = remoteCli.DirSyncApply(syncCtx, protocol.DirSyncApplyRequest{Dir: req.TargetDir, Files: payloads, DeletePaths: toDelete})
	return res, err
}

func relPaths(files []protocol.DirSyncFileMeta) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.RelPath
	}
	return out
}

func confineSyncPath(root, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || !filepath.IsLocal(clean) {
		return "", fmt.Errorf("sync path %q escapes directory root", rel)
	}
	return filepath.Join(root, clean), nil
}

func removeSyncFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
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

func copySyncFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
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
