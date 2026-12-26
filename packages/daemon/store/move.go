//go:build !js

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// hostTables belong to one computer: who may reach it, what it is connected to and what runs on it. They never leave it, and a database that comes from another computer gets those of the computer it comes to.
var hostTables = []string{
	"access_principals", "access_credentials", "access_invitations", "push_devices",
	"fleet_members", "connected_hosts", "cloud_nodes", "cloud_charges", "plugins",
}

// passingTables hold what is under way between computers or waits for this daemon. It means nothing anywhere else.
var passingTables = []string{"mirrors", "session_moves", "placement_receipts", "restart_held_sessions", "schedule_trigger_queue"}

// CopyForMove writes a copy of the database to dir/kaji.db without the rows of hostTables and passingTables. The daemon may be running.
func CopyForMove(homeDir, dir string) error {
	db, err := openFile(databasePath(homeDir))
	if err != nil {
		return err
	}
	err = writeCopy(db, dir, "kaji.db", slowCopyTimeout)
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	s, err := openDatabase(dir)
	if err != nil {
		return err
	}
	for _, table := range slices.Concat(hostTables, passingTables) {
		if err == nil {
			err = clearTable(s.db, table)
		}
	}
	if err == nil {
		_, err = s.db.Exec(`DELETE FROM secrets WHERE scope = 'internal' AND name LIKE 'cloud.setup.%'`)
	}
	if err == nil {
		// A deleted row stays readable in the file until its page is written again.
		_, err = s.db.Exec(`VACUUM`)
	}
	return errors.Join(err, s.Close())
}

// OpenMoved opens the database of CopyForMove in dir and brings it to the tables of this version.
func OpenMoved(dir string) (*Store, error) {
	if err := checkFile(filepath.Join(dir, "kaji.db")); err != nil {
		return nil, err
	}
	return Open(dir)
}

func clearTable(db *sql.DB, table string) error {
	var has bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)`, table).Scan(&has); err != nil || !has {
		return err
	}
	_, err := db.Exec(`DELETE FROM ` + table)
	return err
}

// TakeHostRows replaces the rows of hostTables with those of the database in homeDir. The settings of the plugins there win over the ones s has. No daemon may use homeDir.
func (s *Store) TakeHostRows(homeDir string) error {
	path := databasePath(homeDir)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS host`, path); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, `DETACH DATABASE host`)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Only the end result has to fit together, not the order of the tables.
	if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON`); err != nil {
		return err
	}
	for _, table := range slices.Concat(hostTables, []string{"plugin_settings"}) {
		have, err := columns(tx, "main", table)
		if err != nil {
			return err
		}
		if len(have) == 0 {
			continue
		}
		if table != "plugin_settings" {
			if _, err := tx.Exec(`DELETE FROM main.` + table); err != nil {
				return err
			}
		}
		host, err := columns(tx, "host", table)
		if err != nil {
			return err
		}
		both := slices.DeleteFunc(have, func(c string) bool { return !slices.Contains(host, c) })
		if len(both) == 0 {
			continue
		}
		list := `"` + strings.Join(both, `", "`) + `"`
		if _, err := tx.Exec(fmt.Sprintf(`INSERT OR REPLACE INTO main.%[1]s(%[2]s) SELECT %[2]s FROM host.%[1]s`, table, list)); err != nil {
			return fmt.Errorf("keep %s: %w", table, err)
		}
	}
	return tx.Commit()
}

func columns(tx *sql.Tx, schema, table string) ([]string, error) {
	rows, err := tx.Query(`SELECT name FROM pragma_table_info(?, ?)`, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// InternalSecretNames lists the daemon's own sealed values whose name starts with prefix.
func (s *Store) InternalSecretNames(prefix string) ([]string, error) {
	rows, err := s.roDB().Query(`SELECT name FROM secrets WHERE scope = 'internal' AND substr(name, 1, length(?)) = ? ORDER BY name`, prefix, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// Stopped counts what StopOwnWork stopped.
type Stopped struct {
	Schedules    int64 `json:"schedules"`
	Bots         int64 `json:"bots"`
	Boards       int64 `json:"boards"`
	Goals        int64 `json:"goals"`
	Messages     int64 `json:"messages"`
	WorkflowRuns int64 `json:"workflowRuns"`
}

// StopOwnWork pauses everything in the database that starts work without the user, for a copy that runs beside the daemon it was made from: each schedule would run twice, and each waiting message would be sent twice.
func (s *Store) StopOwnWork() (Stopped, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return Stopped{}, err
	}
	defer tx.Rollback()
	var out Stopped
	if err := tx.QueryRow(`SELECT COALESCE(SUM(COALESCE(json_array_length(data, '$.laterMessages'), 0) + COALESCE(json_array_length(data, '$.queuedMessages'), 0)), 0) FROM sessions`).Scan(&out.Messages); err != nil {
		return Stopped{}, err
	}
	for _, step := range []struct {
		count *int64
		query string
	}{
		{&out.Schedules, `UPDATE schedules SET data = json_set(data, '$.paused', json('true')) WHERE NOT COALESCE(json_extract(data, '$.paused'), 0)`},
		{&out.Bots, `UPDATE bots SET data = json_set(data, '$.paused', json('true')) WHERE NOT COALESCE(json_extract(data, '$.paused'), 0)`},
		{nil, `UPDATE bot_items SET data = json_set(data, '$.studio.autoResume', json('false')) WHERE json_extract(data, '$.studio.autoResume')`},
		{&out.Boards, `UPDATE boards SET data = json_set(data, '$.autoRun.enabled', json('false')) WHERE json_extract(data, '$.autoRun.enabled')`},
		{&out.Goals, `UPDATE sessions SET data = json_set(data, '$.goal.status', 'paused') WHERE json_extract(data, '$.goal.status') IN ('active', 'usageLimited')`},
		{nil, `UPDATE sessions SET data = json_remove(data, '$.laterMessages', '$.queuedMessages', '$.labels.resume_on_startup')`},
		{nil, `UPDATE sessions SET data = json_set(data, '$.usageLimit.autoResume', json('false')) WHERE json_extract(data, '$.usageLimit.autoResume')`},
		{&out.WorkflowRuns, `UPDATE workflow_runs SET data = json_set(json_remove(data, '$.pendingGate'), '$.status', 'canceled') WHERE json_extract(data, '$.status') IN ('queued', 'running', 'waiting_gate')`},
		{nil, `DELETE FROM swarms`},
		{nil, `DELETE FROM finish_subscriptions`},
		{nil, `DELETE FROM parent_questions`},
		{nil, `DELETE FROM restacks WHERE status = 'pending'`},
	} {
		res, err := tx.Exec(step.query)
		if err != nil {
			return Stopped{}, err
		}
		if step.count != nil {
			if *step.count, err = res.RowsAffected(); err != nil {
				return Stopped{}, err
			}
		}
	}
	return out, tx.Commit()
}
