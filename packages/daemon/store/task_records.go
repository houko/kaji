//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The task ledger (protocol.TaskRecord): the daemon's own records and the copies of those of its connected hosts, told apart by server_id. Nothing deletes rows, because the ledger is what is left of a task once its session or its host is gone. rev orders the changes of one daemon's records; a copy keeps the rev of its original, so the highest one is where the next sync goes on.
const taskRecordsSchema = `
CREATE TABLE IF NOT EXISTS task_records (
	server_id TEXT NOT NULL,
	id TEXT NOT NULL,
	session_id TEXT NOT NULL DEFAULT '',
	rev INTEGER NOT NULL,
	data TEXT NOT NULL,
	PRIMARY KEY (server_id, id)
);
CREATE INDEX IF NOT EXISTS idx_task_records_rev ON task_records(server_id, rev);
CREATE INDEX IF NOT EXISTS idx_task_records_session ON task_records(session_id);
`

func (s *Store) migrateTaskRecords() error {
	_, err := s.db.Exec(taskRecordsSchema)
	return err
}

// SaveTaskRecord inserts or replaces a record of the daemon r.ServerID, which is this one. The revision is at least the time, so that it also grows past those that were given out before an older copy of the database was restored.
func (s *Store) SaveTaskRecord(r protocol.TaskRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO task_records(server_id, id, session_id, rev, data)
		VALUES (?1, ?2, ?3, max(?4, (SELECT coalesce(max(rev), 0) + 1 FROM task_records WHERE server_id = ?1)), ?5)
		ON CONFLICT(server_id, id) DO UPDATE SET session_id=excluded.session_id, rev=excluded.rev, data=excluded.data
	`, r.ServerID, r.ID, r.SessionID, time.Now().UnixMicro(), string(b))
	return err
}

// CopyTaskRecords stores a page of the records of another daemon, which ends at revision rev. An acceptance check that was recorded here is kept while the other daemon does not have a newer one.
func (s *Store) CopyTaskRecords(serverID string, records []protocol.TaskRecord, revs []int64) error {
	if len(records) != len(revs) {
		return errors.New("every task record needs a revision")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i, r := range records {
		r.ServerID = serverID
		var raw string
		switch err := tx.QueryRow(`SELECT data FROM task_records WHERE server_id = ? AND id = ?`, serverID, r.ID).Scan(&raw); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			var last protocol.TaskRecord
			if json.Unmarshal([]byte(raw), &last) == nil && last.Acceptance != nil && (r.Acceptance == nil || r.Acceptance.At.Before(last.Acceptance.At)) {
				r.Acceptance = last.Acceptance
			}
		}
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO task_records(server_id, id, session_id, rev, data) VALUES (?, ?, ?, ?, ?)`, serverID, r.ID, r.SessionID, revs[i], string(b)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReplaceTaskCopy changes the copy of a record without a new revision, so that the next sync goes on where the last one ended.
func (s *Store) ReplaceTaskCopy(r protocol.TaskRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`UPDATE task_records SET data = ? WHERE server_id = ? AND id = ?`, string(b), r.ServerID, r.ID)
	return err
}

// TaskRevision is the highest revision stored for a daemon, 0 without records.
func (s *Store) TaskRevision(serverID string) (rev int64, err error) {
	err = s.roDB().QueryRow(`SELECT coalesce(max(rev), 0) FROM task_records WHERE server_id = ?`, serverID).Scan(&rev)
	return rev, err
}

// TaskRecordsAfter returns up to limit records of a daemon that changed after rev, in the order they changed, each with its revision.
func (s *Store) TaskRecordsAfter(serverID string, rev int64, limit int) ([]protocol.TaskRecord, []int64, error) {
	return s.queryTaskRecords(`SELECT data, rev FROM task_records WHERE server_id = ? AND rev > ? ORDER BY rev LIMIT ?`, serverID, rev, limit)
}

// TaskRecords returns the records of all daemons.
func (s *Store) TaskRecords() ([]protocol.TaskRecord, error) {
	out, _, err := s.queryTaskRecords(`SELECT data, rev FROM task_records`)
	return out, err
}

// OwnTaskRecords returns the records of one daemon.
func (s *Store) OwnTaskRecords(serverID string) ([]protocol.TaskRecord, error) {
	out, _, err := s.queryTaskRecords(`SELECT data, rev FROM task_records WHERE server_id = ?`, serverID)
	return out, err
}

// TaskRecord returns the record of a daemon by its ID.
func (s *Store) TaskRecord(serverID, id string) (protocol.TaskRecord, bool, error) {
	return first(s.queryTaskRecords(`SELECT data, rev FROM task_records WHERE server_id = ? AND id = ?`, serverID, id))
}

// TaskRecordOfSession returns the record a session of a daemon works on.
func (s *Store) TaskRecordOfSession(serverID, sessionID string) (protocol.TaskRecord, bool, error) {
	return first(s.queryTaskRecords(`SELECT data, rev FROM task_records WHERE server_id = ? AND session_id = ? ORDER BY rev DESC LIMIT 1`, serverID, sessionID))
}

func first(records []protocol.TaskRecord, _ []int64, err error) (protocol.TaskRecord, bool, error) {
	if err != nil || len(records) == 0 {
		return protocol.TaskRecord{}, false, err
	}
	return records[0], true, nil
}

func (s *Store) queryTaskRecords(query string, args ...any) ([]protocol.TaskRecord, []int64, error) {
	rows, err := s.roDB().Query(query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []protocol.TaskRecord
	var revs []int64
	for rows.Next() {
		var raw []byte
		var rev int64
		if err := rows.Scan(&raw, &rev); err != nil {
			return nil, nil, err
		}
		var r protocol.TaskRecord
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, nil, err
		}
		out, revs = append(out, r), append(revs, rev)
	}
	return out, revs, rows.Err()
}
