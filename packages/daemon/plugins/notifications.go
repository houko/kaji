//go:build !js

package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Limits mirror Paseo's PluginNotificationDispatcher so payloads fit APNs/FCM envelopes.
const (
	maxNotificationTitleChars  = 160
	maxNotificationBodyChars   = 500
	maxNotificationKeyChars    = 128
	maxNotificationOpenIDChars = 256
	maxNotificationOpenBytes   = 1024
	maxNotificationDataBytes   = 1024
	notificationDedupWindow    = 60 * time.Second
	maxDedupKeysPerPlugin      = 512
	notificationBurstCapacity  = 10
	notificationRefillInterval = 6 * time.Second
)

// Notification send outcomes returned to the plugin process.
const (
	NotificationSent         = "sent"
	NotificationDeduplicated = "deduplicated"
	NotificationRateLimited  = "rate_limited"
)

// NotificationInput is what a plugin sends with notification.send.
type NotificationInput struct {
	Title string                           `json:"title"`
	Body  string                           `json:"body"`
	Key   string                           `json:"key,omitempty"`
	Open  *protocol.PluginNotificationOpen `json:"open,omitempty"`
	Data  map[string]any                   `json:"data,omitempty"`
}

type pluginNotifyState struct {
	tokens     float64
	lastRefill time.Time
	seen       map[string]time.Time
}

type notificationLimiter struct {
	mu    sync.Mutex
	now   func() time.Time
	state map[string]*pluginNotifyState
}

func newNotificationLimiter() *notificationLimiter {
	return &notificationLimiter{now: time.Now, state: make(map[string]*pluginNotifyState)}
}

// reset clears a plugin's deduplication and rate-limit state when it stops.
func (l *notificationLimiter) reset(pluginID string) {
	l.mu.Lock()
	delete(l.state, pluginID)
	l.mu.Unlock()
}

func truncateChars(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	trimmed := strings.TrimRight(string(r[:max-3]), " \t\r\n")
	if trimmed == "" {
		return string(r[:max])
	}
	return trimmed + "..."
}

// ValidateNotification normalizes a plugin notification or explains why it is invalid.
func ValidateNotification(in NotificationInput) (NotificationInput, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return in, errors.New("plugin notification title is required")
	}
	out := NotificationInput{
		Title: truncateChars(title, maxNotificationTitleChars),
		Body:  truncateChars(strings.TrimSpace(in.Body), maxNotificationBodyChars),
	}
	if in.Key != "" {
		key := strings.TrimSpace(in.Key)
		if key == "" || utf8.RuneCountInString(key) > maxNotificationKeyChars {
			return in, fmt.Errorf("plugin notification key must be 1 to %d characters", maxNotificationKeyChars)
		}
		out.Key = key
	}
	if in.Open != nil {
		open, err := validateOpenTarget(*in.Open)
		if err != nil {
			return in, err
		}
		out.Open = &open
	}
	if in.Data != nil {
		b, err := json.Marshal(in.Data)
		if err != nil {
			return in, errors.New("plugin notification data must be a plain JSON object")
		}
		if len(b) > maxNotificationDataBytes {
			return in, fmt.Errorf("plugin notification data must not exceed %d UTF-8 bytes", maxNotificationDataBytes)
		}
		out.Data = in.Data
	}
	return out, nil
}

func validateOpenID(v, field string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || utf8.RuneCountInString(v) > maxNotificationOpenIDChars {
		return "", fmt.Errorf("plugin notification %s must be 1 to %d characters", field, maxNotificationOpenIDChars)
	}
	return v, nil
}

func validateOpenTarget(o protocol.PluginNotificationOpen) (protocol.PluginNotificationOpen, error) {
	var out protocol.PluginNotificationOpen
	var err error
	switch o.Type {
	case "session":
		out.Type = "session"
		out.SessionID, err = validateOpenID(o.SessionID, "open.sessionId")
	case "workspace":
		out.Type = "workspace"
		out.WorkspaceID, err = validateOpenID(o.WorkspaceID, "open.workspaceId")
	case "screen":
		out.Type = "screen"
		out.ScreenID, err = validateOpenID(o.ScreenID, "open.screenId")
		for k := range o.Params {
			if strings.TrimSpace(k) == "" {
				return out, errors.New("plugin notification open.params must be an object of strings")
			}
		}
		out.Params = o.Params
	default:
		return out, fmt.Errorf("invalid plugin notification open target type: %q", o.Type)
	}
	if err != nil {
		return out, err
	}
	if b, _ := json.Marshal(out); len(b) > maxNotificationOpenBytes {
		return out, fmt.Errorf("plugin notification open must not exceed %d UTF-8 bytes", maxNotificationOpenBytes)
	}
	return out, nil
}

// admit applies per-key deduplication (60 s) and a per-plugin token bucket (burst 10, refill 1 per 6 s).
func (l *notificationLimiter) admit(pluginID, key string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	st := l.state[pluginID]
	if st == nil {
		st = &pluginNotifyState{tokens: notificationBurstCapacity, lastRefill: now, seen: make(map[string]time.Time)}
		l.state[pluginID] = st
	}
	for k, at := range st.seen {
		if now.Sub(at) >= notificationDedupWindow {
			delete(st.seen, k)
		}
	}
	if key != "" {
		if _, dup := st.seen[key]; dup {
			return NotificationDeduplicated
		}
	}
	elapsed := now.Sub(st.lastRefill)
	if refill := float64(elapsed) / float64(notificationRefillInterval); refill > 0 {
		st.tokens = min(notificationBurstCapacity, st.tokens+refill)
		st.lastRefill = now
	}
	if st.tokens < 1 {
		return NotificationRateLimited
	}
	st.tokens--
	if key != "" {
		if len(st.seen) >= maxDedupKeysPerPlugin {
			oldestKey, oldestAt := "", now
			for k, at := range st.seen {
				if at.Before(oldestAt) || oldestKey == "" {
					oldestKey, oldestAt = k, at
				}
			}
			delete(st.seen, oldestKey)
		}
		st.seen[key] = now
	}
	return NotificationSent
}

// dispatchNotification validates, rate-limits, and delivers a plugin notification through the host.
func (m *Manager) dispatchNotification(pluginID string, in NotificationInput) (string, string, error) {
	norm, err := ValidateNotification(in)
	if err != nil {
		return "", "", err
	}
	outcome := m.notify.admit(pluginID, norm.Key)
	if outcome != NotificationSent {
		return outcome, "", nil
	}
	n := protocol.PluginNotification{
		NotificationID: "pn-" + uuid.NewString(),
		PluginID:       pluginID,
		Key:            norm.Key,
		Title:          norm.Title,
		Body:           norm.Body,
		Open:           norm.Open,
		Data:           norm.Data,
		CreatedAt:      time.Now().UTC(),
	}
	if h := m.getHost(); h != nil {
		h.PluginNotification(n)
	}
	return NotificationSent, n.NotificationID, nil
}
