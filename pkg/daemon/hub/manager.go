//go:build !js

package hub

import (
	"bytes"
	"context"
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
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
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
		if healthURL == "" {
			continue
		}
		start := time.Now()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if hosts[i].AuthToken != "" {
			req.Header.Set("X-Kaji-Token", hosts[i].AuthToken)
		}
		resp, err := m.httpCli.Do(req)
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

// --- Directory Sync ---

// SyncDirectory synchronizes files from req.SourceDir into req.TargetDir, skipping .git and matching exclude patterns.
func (m *Manager) SyncDirectory(req protocol.DirectorySyncRequest) (protocol.DirectorySyncResult, error) {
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
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, dev := range devices {
		var targetURL string
		var payload any
		switch {
		case strings.HasPrefix(dev.Token, "ExponentPushToken[") || strings.HasPrefix(dev.Token, "ExpoPushToken["):
			targetURL = "https://exp.host/--/api/v2/push/send"
			payload = map[string]any{
				"to":       dev.Token,
				"title":    title,
				"body":     body,
				"sound":    "default",
				"priority": "high",
				"data":     data,
			}
		case dev.EndpointURL != "":
			targetURL = dev.EndpointURL
			payload = map[string]any{
				"token": dev.Token,
				"title": title,
				"body":  body,
				"data":  data,
			}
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
