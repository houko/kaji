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
	if strings.TrimSpace(h.URL) == "" && strings.TrimSpace(h.RelayURL) == "" {
		return protocol.ConnectedHost{}, errors.New("host url or relayUrl is required")
	}
	if strings.TrimSpace(h.ID) == "" {
		h.ID = "host-" + uuid.NewString()[:8]
	}
	if strings.TrimSpace(h.Name) == "" {
		h.Name = h.URL
		if h.Name == "" {
			h.Name = h.RelayURL
		}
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
	u = strings.TrimSuffix(u, "/relay/ws")
	return strings.TrimRight(u, "/") + "/health"
}

// --- Directory Sync (Local & Cross-Host over WebSocket / E2EE Relay) ---

// SyncDirectory synchronizes files locally or across hosts when TargetHostID is set.
func (m *Manager) SyncDirectory(req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
	return m.SyncDirectoryWithContext(context.Background(), req)
}

// SyncDirectoryWithContext performs local or cross-host SHA-256 incremental directory sync.
func (m *Manager) SyncDirectoryWithContext(ctx context.Context, req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
	if strings.TrimSpace(req.TargetHostID) != "" {
		return m.syncRemoteDirectory(ctx, req)
	}
	return m.syncLocalDirectory(req)
}

func (m *Manager) syncLocalDirectory(req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
	src, err := filepath.Abs(req.SourceDir)
	if err != nil {
		return protocol.DirectorySyncResult{}, err
	}
	dst, err := filepath.Abs(req.TargetDir)
	if err != nil {
		return protocol.DirectorySyncResult{}, err
	}
	if src == dst {
		return protocol.DirectorySyncResult{}, errors.New("source and target directories must differ")
	}
	srcInfo, err := os.Stat(src)
	if err != nil || !srcInfo.IsDir() {
		return protocol.DirectorySyncResult{}, fmt.Errorf("source directory %q not found", src)
	}

	res := protocol.DirectorySyncResult{DryRun: req.DryRun}
	srcFiles := make(map[string]bool)
	excludes := append([]string{".git", "node_modules", ".nsgo"}, req.Exclude...)

	err = filepath.WalkDir(src, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return nil
		}
		for _, ex := range excludes {
			if d.Name() == ex || rel == ex {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if d.IsDir() {
			return nil
		}
		srcFiles[rel] = true
		info, err := d.Info()
		if err != nil {
			return nil
		}
		dstPath := filepath.Join(dst, rel)
		dstInfo, dstErr := os.Stat(dstPath)
		if dstErr == nil && dstInfo.Size() == info.Size() && !info.ModTime().After(dstInfo.ModTime().Add(time.Second)) {
			res.Skipped++
			return nil
		}
		isNew := dstErr != nil
		if !req.DryRun {
			if err := copySyncFile(p, dstPath, info.Mode()); err != nil {
				return err
			}
		}
		res.Bytes += info.Size()
		if isNew {
			res.Copied = append(res.Copied, rel)
		} else {
			res.Updated = append(res.Updated, rel)
		}
		return nil
	})
	if err != nil {
		return res, err
	}

	if req.DeleteExtra {
		_ = filepath.WalkDir(dst, func(p string, d os.DirEntry, werr error) error {
			if werr != nil || d.IsDir() {
				if d != nil && d.IsDir() && d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(dst, p)
			if err != nil || rel == "." {
				return nil
			}
			if !srcFiles[rel] {
				if !req.DryRun {
					_ = os.Remove(p)
				}
				res.Deleted = append(res.Deleted, rel)
			}
			return nil
		})
	}
	return res, nil
}

// BuildManifest scans dir and computes SHA-256 hashes for incremental cross-host sync.
func (m *Manager) BuildManifest(dir string, extraExcludes []string) ([]protocol.DirSyncFileMeta, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("sync directory %q is not accessible", dir)
	}
	excludes := append([]string{".git", "node_modules", ".nsgo"}, extraExcludes...)
	var out []protocol.DirSyncFileMeta
	err = filepath.WalkDir(abs, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		rel, err := filepath.Rel(abs, p)
		if err != nil || rel == "." {
			return nil
		}
		for _, ex := range excludes {
			if d.Name() == ex || rel == ex {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		hash, err := fileSHA256(p)
		if err != nil {
			return nil
		}
		out = append(out, protocol.DirSyncFileMeta{
			RelPath: filepath.ToSlash(rel),
			Size:    fi.Size(),
			SHA256:  hash,
			Mode:    uint32(fi.Mode().Perm()),
			ModTime: fi.ModTime().Unix(),
		})
		return nil
	})
	return out, err
}

// ReadSyncFiles reads a set of relative paths from req.Dir as base64 payloads for remote pull sync.
func (m *Manager) ReadSyncFiles(req protocol.DirSyncReadRequest) ([]protocol.DirSyncFilePayload, error) {
	root, err := filepath.Abs(req.Dir)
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
	root, err := filepath.Abs(req.Dir)
	if err != nil {
		return protocol.DirSyncApplyResponse{}, err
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
			_ = os.Remove(full)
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
	relayPub := ""
	if dialURL == "" && strings.TrimSpace(target.RelayURL) != "" {
		dialURL = strings.TrimSpace(target.RelayURL)
		relayPub = strings.TrimSpace(target.PublicKey)
	}
	if dialURL == "" {
		return protocol.DirectorySyncResult{}, fmt.Errorf("host %q has no URL or relayUrl", target.Name)
	}

	syncCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	remoteCli := client.New(client.Options{
		URL:            dialURL,
		ClientType:     protocol.ClientCLI,
		AuthToken:      target.AuthToken,
		RelayPublicKey: relayPub,
	}, client.EventHandlers{})
	if err := remoteCli.Connect(syncCtx); err != nil {
		return protocol.DirectorySyncResult{}, fmt.Errorf("dial remote host %q: %w", target.Name, err)
	}
	defer remoteCli.Close()

	direction := strings.ToLower(strings.TrimSpace(req.Direction))
	if direction == "" {
		direction = "push"
	}

	res := protocol.DirectorySyncResult{
		DryRun:   req.DryRun,
		Remote:   true,
		HostName: target.Name,
	}

	localFiles, err := m.BuildManifest(req.SourceDir, req.Exclude)
	if err != nil {
		return res, err
	}
	remoteManifestResp, err := remoteCli.DirSyncManifest(syncCtx, protocol.DirSyncManifestRequest{
		Dir:     req.TargetDir,
		Exclude: req.Exclude,
	})
	if err != nil {
		return res, fmt.Errorf("remote manifest: %w", err)
	}

	localMap := make(map[string]protocol.DirSyncFileMeta, len(localFiles))
	for _, f := range localFiles {
		localMap[f.RelPath] = f
	}
	remoteMap := make(map[string]protocol.DirSyncFileMeta, len(remoteManifestResp.Files))
	for _, f := range remoteManifestResp.Files {
		remoteMap[f.RelPath] = f
	}

	if direction == "pull" {
		// Pull: remote (TargetDir) -> local (SourceDir)
		var toFetch []string
		for _, rf := range remoteManifestResp.Files {
			lf, exists := localMap[rf.RelPath]
			if exists && lf.SHA256 == rf.SHA256 {
				res.Skipped++
				continue
			}
			toFetch = append(toFetch, rf.RelPath)
			res.Bytes += rf.Size
			if exists {
				res.Updated = append(res.Updated, rf.RelPath)
			} else {
				res.Copied = append(res.Copied, rf.RelPath)
			}
		}
		var toDelete []string
		if req.DeleteExtra {
			for rel := range localMap {
				if _, ok := remoteMap[rel]; !ok {
					toDelete = append(toDelete, rel)
					res.Deleted = append(res.Deleted, rel)
				}
			}
		}
		if req.DryRun || (len(toFetch) == 0 && len(toDelete) == 0) {
			return res, nil
		}
		var pulled []protocol.DirSyncFilePayload
		if len(toFetch) > 0 {
			readResp, err := remoteCli.DirSyncRead(syncCtx, protocol.DirSyncReadRequest{
				Dir:   req.TargetDir,
				Paths: toFetch,
			})
			if err != nil {
				return res, fmt.Errorf("remote read: %w", err)
			}
			pulled = readResp.Files
		}
		_, err = m.ApplySyncBatch(protocol.DirSyncApplyRequest{
			Dir:         req.SourceDir,
			Files:       pulled,
			DeletePaths: toDelete,
			DryRun:      req.DryRun,
		})
		return res, err
	}

	// Push (default): local (SourceDir) -> remote (TargetDir)
	var toSend []string
	for _, lf := range localFiles {
		rf, exists := remoteMap[lf.RelPath]
		if exists && rf.SHA256 == lf.SHA256 {
			res.Skipped++
			continue
		}
		toSend = append(toSend, lf.RelPath)
		res.Bytes += lf.Size
		if exists {
			res.Updated = append(res.Updated, lf.RelPath)
		} else {
			res.Copied = append(res.Copied, lf.RelPath)
		}
	}
	var toDelete []string
	if req.DeleteExtra {
		for rel := range remoteMap {
			if _, ok := localMap[rel]; !ok {
				toDelete = append(toDelete, rel)
				res.Deleted = append(res.Deleted, rel)
			}
		}
	}
	if req.DryRun || (len(toSend) == 0 && len(toDelete) == 0) {
		return res, nil
	}
	payloads, err := m.ReadSyncFiles(protocol.DirSyncReadRequest{
		Dir:   req.SourceDir,
		Paths: toSend,
	})
	if err != nil {
		return res, err
	}
	_, err = remoteCli.DirSyncApply(syncCtx, protocol.DirSyncApplyRequest{
		Dir:         req.TargetDir,
		Files:       payloads,
		DeletePaths: toDelete,
		DryRun:      req.DryRun,
	})
	return res, err
}

func confineSyncPath(root, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("sync path %q escapes directory root", rel)
	}
	full := filepath.Join(root, clean)
	r, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(r, "..") {
		return "", fmt.Errorf("sync path %q escapes directory root", rel)
	}
	return full, nil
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
