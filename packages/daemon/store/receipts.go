//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// receiptRetention bounds how long creation and message receipts stay replayable; a client retry arrives within seconds, so a month is generous.
const receiptRetention = 30 * 24 * time.Hour

const receiptsSchema = `
CREATE TABLE IF NOT EXISTS creation_receipts (
	identity TEXT PRIMARY KEY,
	fingerprint TEXT NOT NULL,
	in_flight TEXT NOT NULL DEFAULT '',
	snapshot TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_creation_receipts_updated ON creation_receipts(updated_at);

CREATE TABLE IF NOT EXISTS message_receipts (
	session_id TEXT NOT NULL,
	message_id TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	state TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (session_id, message_id)
);
CREATE INDEX IF NOT EXISTS idx_message_receipts_updated ON message_receipts(updated_at);

CREATE TABLE IF NOT EXISTS placement_receipts (
	key TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// CreationReceipt persists one keyed workspace/session creation so a retried request replays its outcome instead of creating twice.
type CreationReceipt struct {
	Fingerprint string
	// InFlight names the side-effecting stage in progress; it survives a crash so recovery can tell a clean retry from an unknown outcome.
	InFlight protocol.CreationStage
	Snapshot protocol.CreationSnapshot
}

// PlacementReceipt records where a keyed creation was placed, so that a retry goes to the same host instead of starting the work a second time on another.
type PlacementReceipt struct {
	// HostID is the connected host, or empty for this one.
	HostID     string `json:"hostId,omitempty"`
	HostName   string `json:"hostName,omitempty"`
	ProjectID  string `json:"projectId,omitempty"`
	BaseBranch string `json:"baseBranch,omitempty"`
	// Why says why the host was chosen.
	Why string `json:"why,omitempty"`
	// TaskLabels are the labels the session got for the task ledger.
	TaskLabels map[string]string `json:"taskLabels,omitempty"`
	// HostRules are the rules the host was chosen by. A key that comes back with other rules asks for other work.
	protocol.HostRules
}

// Message receipt states.
const (
	MessageReceiptPending   = "pending"
	MessageReceiptCompleted = "completed"
)

// MessageReceipt records that a client message ID was delivered to a session.
type MessageReceipt struct {
	Fingerprint string
	State       string
}

func (s *Store) migrateReceipts() error {
	if _, err := s.db.Exec(receiptsSchema); err != nil {
		return err
	}
	return s.PruneReceipts(time.Now().Add(-receiptRetention))
}

// PruneReceipts drops creation and message receipts last touched before cutoff.
func (s *Store) PruneReceipts(cutoff time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM creation_receipts WHERE updated_at < ?`, cutoff.UnixNano()); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM placement_receipts WHERE updated_at < ?`, cutoff.UnixNano()); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM message_receipts WHERE updated_at < ?`, cutoff.UnixNano()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetPlacementReceipt(key string) (r PlacementReceipt, ok bool, err error) {
	var raw string
	err = s.roDB().QueryRow(`SELECT data FROM placement_receipts WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	return r, true, json.Unmarshal([]byte(raw), &r)
}

func (s *Store) SavePlacementReceipt(key string, r PlacementReceipt) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO placement_receipts(key, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, key, string(b), time.Now().UnixNano())
	return err
}

func (s *Store) GetCreationReceipt(identity string) (CreationReceipt, bool, error) {
	var fp, inFlight string
	var raw []byte
	err := s.roDB().QueryRow(`SELECT fingerprint, in_flight, snapshot FROM creation_receipts WHERE identity = ?`, identity).Scan(&fp, &inFlight, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return CreationReceipt{}, false, nil
	}
	if err != nil {
		return CreationReceipt{}, false, err
	}
	r := CreationReceipt{Fingerprint: fp, InFlight: protocol.CreationStage(inFlight)}
	return r, true, json.Unmarshal(raw, &r.Snapshot)
}

func (s *Store) SaveCreationReceipt(identity string, r CreationReceipt) error {
	b, err := json.Marshal(r.Snapshot)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO creation_receipts(identity, fingerprint, in_flight, snapshot, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(identity) DO UPDATE SET fingerprint=excluded.fingerprint, in_flight=excluded.in_flight, snapshot=excluded.snapshot, updated_at=excluded.updated_at
	`, identity, r.Fingerprint, string(r.InFlight), string(b), time.Now().UnixNano())
	return err
}

func (s *Store) GetMessageReceipt(sessionID, messageID string) (MessageReceipt, bool, error) {
	var r MessageReceipt
	err := s.roDB().QueryRow(`SELECT fingerprint, state FROM message_receipts WHERE session_id = ? AND message_id = ?`, sessionID, messageID).Scan(&r.Fingerprint, &r.State)
	if errors.Is(err, sql.ErrNoRows) {
		return MessageReceipt{}, false, nil
	}
	if err != nil {
		return MessageReceipt{}, false, err
	}
	return r, true, nil
}

func (s *Store) SaveMessageReceipt(sessionID, messageID string, r MessageReceipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO message_receipts(session_id, message_id, fingerprint, state, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(session_id, message_id) DO UPDATE SET fingerprint=excluded.fingerprint, state=excluded.state, updated_at=excluded.updated_at
	`, sessionID, messageID, r.Fingerprint, r.State, time.Now().UnixNano())
	return err
}

func (s *Store) DeleteMessageReceipt(sessionID, messageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM message_receipts WHERE session_id = ? AND message_id = ?`, sessionID, messageID)
	return err
}
