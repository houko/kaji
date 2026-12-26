//go:build !js

package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Inbound webhook persistence: one endpoint per schedule or workflow with its signing secret (kept here, never in the schedule or workflow row), delivery receipts for deduplication, the durable queue of event-started schedule runs, and the last status each schedule PR trigger saw.
const webhooksSchema = `
CREATE TABLE IF NOT EXISTS webhook_endpoints (
	id TEXT PRIMARY KEY,
	target_kind TEXT NOT NULL,
	target_id TEXT NOT NULL,
	preset TEXT NOT NULL,
	secret TEXT NOT NULL,
	revealed INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	last_delivery_at INTEGER NOT NULL DEFAULT 0,
	UNIQUE (target_kind, target_id)
);

CREATE TABLE IF NOT EXISTS webhook_deliveries (
	endpoint_id TEXT NOT NULL,
	delivery_id TEXT NOT NULL,
	received_at INTEGER NOT NULL,
	PRIMARY KEY (endpoint_id, delivery_id)
);
CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_received ON webhook_deliveries(received_at);

CREATE TABLE IF NOT EXISTS webhook_log (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	endpoint_id TEXT NOT NULL,
	at INTEGER NOT NULL,
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_webhook_log_endpoint ON webhook_log(endpoint_id, seq);
CREATE INDEX IF NOT EXISTS idx_webhook_log_at ON webhook_log(at);

CREATE TABLE IF NOT EXISTS schedule_trigger_queue (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	schedule_id TEXT NOT NULL,
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_schedule_trigger_queue_sched ON schedule_trigger_queue(schedule_id, seq);

CREATE TABLE IF NOT EXISTS schedule_pr_triggers (
	schedule_id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);
`

// ErrWebhookSecretRevealed is returned when an endpoint's secret was already shown; rotating it shows a new one.
var ErrWebhookSecretRevealed = errors.New("the webhook secret was already shown; rotate it to get a new one")

// ErrWebhookSenderSecret is returned when a secret is asked of an endpoint whose sender makes it.
var ErrWebhookSenderSecret = errors.New("the sender makes this webhook's secret; copy it from the sender's settings")

// WebhookEndpoint is a stored inbound endpoint, secret included.
type WebhookEndpoint struct {
	ID             string
	TargetKind     string
	TargetID       string
	Preset         string
	Secret         string
	Revealed       bool
	CreatedAt      time.Time
	LastDeliveryAt time.Time
}

func (s *Store) migrateWebhooks() error {
	if _, err := s.db.Exec(webhooksSchema); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM webhook_log WHERE at < ?`, time.Now().Add(-webhookLogAge).UnixNano())
	return err
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

const endpointColumns = `id, target_kind, target_id, preset, secret, revealed, created_at, last_delivery_at`

func scanEndpoint(row interface{ Scan(...any) error }) (WebhookEndpoint, error) {
	var e WebhookEndpoint
	var revealed int
	var created, last int64
	if err := row.Scan(&e.ID, &e.TargetKind, &e.TargetID, &e.Preset, &e.Secret, &revealed, &created, &last); err != nil {
		return e, err
	}
	e.Revealed = revealed != 0
	e.CreatedAt = time.Unix(0, created).UTC()
	if last != 0 {
		e.LastDeliveryAt = time.Unix(0, last).UTC()
	}
	return e, nil
}

func (s *Store) queryEndpoint(where string, args ...any) (WebhookEndpoint, bool, error) {
	e, err := scanEndpoint(s.roDB().QueryRow(`SELECT `+endpointColumns+` FROM webhook_endpoints WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return WebhookEndpoint{}, false, nil
	}
	return e, err == nil, err
}

// WebhookEndpoint returns the endpoint with id.
func (s *Store) WebhookEndpoint(id string) (WebhookEndpoint, bool, error) {
	return s.queryEndpoint(`id = ?`, id)
}

// WebhookEndpointFor returns the endpoint that dispatches to a schedule or workflow.
func (s *Store) WebhookEndpointFor(targetKind, targetID string) (WebhookEndpoint, bool, error) {
	return s.queryEndpoint(`target_kind = ? AND target_id = ?`, targetKind, targetID)
}

// EnsureWebhookEndpoint returns the target's endpoint, creating it with a fresh id and secret the first time, and records preset on it. The id and secret stay the same across later calls, except that a secret made by a sender does not outlive the change to another sender, nor the endpoint's own secret the change to one that makes its own.
func (s *Store) EnsureWebhookEndpoint(targetKind, targetID, preset string) (WebhookEndpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok, err := s.queryEndpoint(`target_kind = ? AND target_id = ?`, targetKind, targetID)
	if err != nil {
		return e, err
	}
	if ok {
		if e.Preset != preset {
			if protocol.WebhookSenderSecret(e.Preset) || protocol.WebhookSenderSecret(preset) {
				e.Secret, e.Revealed = randomHex(32), false
			}
			if _, err := s.db.Exec(`UPDATE webhook_endpoints SET preset = ?, secret = ?, revealed = ? WHERE id = ?`, preset, e.Secret, e.Revealed, e.ID); err != nil {
				return e, err
			}
			e.Preset = preset
		}
		return e, nil
	}
	e = WebhookEndpoint{
		ID:         "wh-" + randomHex(12),
		TargetKind: targetKind,
		TargetID:   targetID,
		Preset:     preset,
		Secret:     randomHex(32),
		CreatedAt:  time.Now().UTC(),
	}
	_, err = s.db.Exec(`INSERT INTO webhook_endpoints(`+endpointColumns+`) VALUES (?, ?, ?, ?, ?, 0, ?, 0)`,
		e.ID, e.TargetKind, e.TargetID, e.Preset, e.Secret, e.CreatedAt.UnixNano())
	return e, err
}

// ListWebhookEndpoints returns every endpoint, oldest first.
func (s *Store) ListWebhookEndpoints() ([]WebhookEndpoint, error) {
	rows, err := s.roDB().Query(`SELECT ` + endpointColumns + ` FROM webhook_endpoints ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WebhookEndpoint
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteWebhookEndpoint removes a target's endpoint with its delivery receipts and log.
func (s *Store) DeleteWebhookEndpoint(targetKind, targetID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM webhook_deliveries WHERE endpoint_id IN (SELECT id FROM webhook_endpoints WHERE target_kind = ? AND target_id = ?)`, targetKind, targetID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM webhook_log WHERE endpoint_id IN (SELECT id FROM webhook_endpoints WHERE target_kind = ? AND target_id = ?)`, targetKind, targetID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM webhook_endpoints WHERE target_kind = ? AND target_id = ?`, targetKind, targetID); err != nil {
		return err
	}
	return tx.Commit()
}

// RevealWebhookSecret returns an endpoint's secret the first time it is asked for and ErrWebhookSecretRevealed after that. rotate replaces the secret with a new one and returns it, so a lost secret can be replaced.
func (s *Store) RevealWebhookSecret(id string, rotate bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok, err := s.queryEndpoint(`id = ?`, id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("webhook endpoint not found")
	}
	if protocol.WebhookSenderSecret(e.Preset) {
		return "", ErrWebhookSenderSecret
	}
	if rotate {
		e.Secret = randomHex(32)
	} else if e.Revealed {
		return "", ErrWebhookSecretRevealed
	}
	if _, err := s.db.Exec(`UPDATE webhook_endpoints SET secret = ?, revealed = 1 WHERE id = ?`, e.Secret, id); err != nil {
		return "", err
	}
	return e.Secret, nil
}

// SetWebhookSecret stores the signing secret the endpoint's sender made.
func (s *Store) SetWebhookSecret(id, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE webhook_endpoints SET secret = ?, revealed = 1 WHERE id = ?`, secret, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(errors.New("webhook endpoint not found"), err)
	}
	return nil
}

// The delivery log of an endpoint keeps its latest lines, and none longer than a week.
const (
	webhookLogKeep = 50
	webhookLogAge  = 7 * 24 * time.Hour
)

// AddWebhookLog appends a delivery to its endpoint's log. A refusal for the same reason as the line before it only counts that line up, so a sender with a wrong secret does not push the others out.
func (s *Store) AddWebhookLog(endpointID string, d protocol.WebhookDelivery) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM webhook_log WHERE at < ?`, d.ReceivedAt.Add(-webhookLogAge).UnixNano()); err != nil {
		return err
	}
	if d.Result == protocol.WebhookResultRefused && !d.Test {
		var seq int64
		var raw string
		var last protocol.WebhookDelivery
		err := tx.QueryRow(`SELECT seq, data FROM webhook_log WHERE endpoint_id = ? ORDER BY seq DESC LIMIT 1`, endpointID).Scan(&seq, &raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && json.Unmarshal([]byte(raw), &last) == nil && last.Result == d.Result && last.Reason == d.Reason && !last.Test {
			d.Count = max(last.Count, 1) + 1
			b, err := json.Marshal(d)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE webhook_log SET at = ?, data = ? WHERE seq = ?`, d.ReceivedAt.UnixNano(), string(b), seq); err != nil {
				return err
			}
			return tx.Commit()
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO webhook_log(endpoint_id, at, data) VALUES (?, ?, ?)`, endpointID, d.ReceivedAt.UnixNano(), string(b)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM webhook_log WHERE endpoint_id = ? AND seq NOT IN (SELECT seq FROM webhook_log WHERE endpoint_id = ? ORDER BY seq DESC LIMIT ?)`, endpointID, endpointID, webhookLogKeep); err != nil {
		return err
	}
	return tx.Commit()
}

// WebhookLog returns an endpoint's logged deliveries, newest first.
func (s *Store) WebhookLog(endpointID string, now time.Time) ([]protocol.WebhookDelivery, error) {
	rows, err := s.roDB().Query(`SELECT seq, data FROM webhook_log WHERE endpoint_id = ? AND at >= ? ORDER BY seq DESC`, endpointID, now.Add(-webhookLogAge).UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.WebhookDelivery{}
	for rows.Next() {
		var seq int64
		var raw string
		if err := rows.Scan(&seq, &raw); err != nil {
			return nil, err
		}
		var d protocol.WebhookDelivery
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return nil, err
		}
		d.ID = seq
		out = append(out, d)
	}
	return out, rows.Err()
}

// ClaimWebhookDelivery records a delivery id for an endpoint and reports whether it is new; receipts older than ttl are dropped first, so a sender's retries within ttl are recognized.
func (s *Store) ClaimWebhookDelivery(endpointID, deliveryID string, now time.Time, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM webhook_deliveries WHERE received_at < ?`, now.Add(-ttl).UnixNano()); err != nil {
		return false, err
	}
	res, err := tx.Exec(`INSERT OR IGNORE INTO webhook_deliveries(endpoint_id, delivery_id, received_at) VALUES (?, ?, ?)`, endpointID, deliveryID, now.UnixNano())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, tx.Commit()
}

// ReleaseWebhookDelivery forgets a claimed delivery that could not be accepted, so the sender's retry is not taken for a duplicate.
func (s *Store) ReleaseWebhookDelivery(endpointID, deliveryID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM webhook_deliveries WHERE endpoint_id = ? AND delivery_id = ?`, endpointID, deliveryID)
	return err
}

// MarkWebhookDelivery records when an endpoint last accepted a verified delivery.
func (s *Store) MarkWebhookDelivery(endpointID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE webhook_endpoints SET last_delivery_at = ? WHERE id = ?`, at.UnixNano(), endpointID)
	return err
}

// EnqueueScheduleTrigger appends an event to the schedule's queue unless it already holds limit events; it reports whether the event was queued.
func (s *Store) EnqueueScheduleTrigger(scheduleID string, t protocol.ScheduleRunTrigger, limit int) (bool, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schedule_trigger_queue WHERE schedule_id = ?`, scheduleID).Scan(&n); err != nil {
		return false, err
	}
	if n >= limit {
		return false, nil
	}
	_, err = s.db.Exec(`INSERT INTO schedule_trigger_queue(schedule_id, data) VALUES (?, ?)`, scheduleID, string(b))
	return err == nil, err
}

// PopScheduleTrigger removes and returns the schedule's oldest queued event.
func (s *Store) PopScheduleTrigger(scheduleID string) (protocol.ScheduleRunTrigger, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var seq int64
	var raw string
	err := s.db.QueryRow(`SELECT seq, data FROM schedule_trigger_queue WHERE schedule_id = ? ORDER BY seq LIMIT 1`, scheduleID).Scan(&seq, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.ScheduleRunTrigger{}, false, nil
	}
	if err != nil {
		return protocol.ScheduleRunTrigger{}, false, err
	}
	if _, err := s.db.Exec(`DELETE FROM schedule_trigger_queue WHERE seq = ?`, seq); err != nil {
		return protocol.ScheduleRunTrigger{}, false, err
	}
	var t protocol.ScheduleRunTrigger
	return t, true, json.Unmarshal([]byte(raw), &t)
}

// HasScheduleTriggers reports whether the schedule has queued events.
func (s *Store) HasScheduleTriggers(scheduleID string) (bool, error) {
	var exists int
	err := s.roDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM schedule_trigger_queue WHERE schedule_id = ?)`, scheduleID).Scan(&exists)
	return exists != 0, err
}

// ClearScheduleTriggers drops the schedule's queued events.
func (s *Store) ClearScheduleTriggers(scheduleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM schedule_trigger_queue WHERE schedule_id = ?`, scheduleID)
	return err
}

// QueuedTriggerSchedules lists the schedules with queued events.
func (s *Store) QueuedTriggerSchedules() ([]string, error) {
	rows, err := s.roDB().Query(`SELECT DISTINCT schedule_id FROM schedule_trigger_queue`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SchedulePRTriggerState returns the last change request state a schedule's PR trigger saw (JSON owned by prwatch.Triggers).
func (s *Store) SchedulePRTriggerState(scheduleID string) ([]byte, bool, error) {
	var raw string
	err := s.roDB().QueryRow(`SELECT data FROM schedule_pr_triggers WHERE schedule_id = ?`, scheduleID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(raw), true, nil
}

// SaveSchedulePRTriggerState stores the state a schedule's PR trigger saw.
func (s *Store) SaveSchedulePRTriggerState(scheduleID string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO schedule_pr_triggers(schedule_id, data) VALUES (?, ?) ON CONFLICT(schedule_id) DO UPDATE SET data = excluded.data`, scheduleID, string(data))
	return err
}

// DeleteSchedulePRTriggerState forgets a schedule's PR trigger state.
func (s *Store) DeleteSchedulePRTriggerState(scheduleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM schedule_pr_triggers WHERE schedule_id = ?`, scheduleID)
	return err
}
