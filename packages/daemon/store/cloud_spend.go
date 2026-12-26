//go:build !js

package store

import (
	"database/sql"
	"errors"
	"time"
)

// What cloud nodes cost, as spans of time at one rate. A node has at most one span without an end. Rows outlive their node, so that destroying one does not give its cost back to the day's budget.
const cloudSpendSchema = `
CREATE TABLE IF NOT EXISTS cloud_spend (
	node_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	started_at INTEGER NOT NULL,
	ended_at INTEGER NOT NULL DEFAULT 0,
	hourly_usd REAL NOT NULL,
	PRIMARY KEY (node_id, started_at)
);
`

// cloudSpendKept is how long ended spans are kept; the budget needs only those of the day.
const cloudSpendKept = 90 * 24 * time.Hour

// importCloudCharges takes over the table that held one row for each node before there were spans, so that an update in the middle of a day does not give back what was spent.
func (s *Store) importCloudCharges() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'cloud_charges'`).Scan(&n); err != nil || n == 0 {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT OR IGNORE INTO cloud_spend(node_id, provider, started_at, ended_at, hourly_usd) SELECT node_id, provider, started_at, ended_at, hourly_usd FROM cloud_charges`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE cloud_charges`); err != nil {
		return err
	}
	return tx.Commit()
}

// CloudSpend is a span during which a node cost the same. End is zero while it goes on.
type CloudSpend struct {
	NodeID     string
	Provider   string
	Start, End time.Time
	HourlyUSD  float64
}

// SetCloudRate records that a node costs hourly US dollars from at on; 0 means that it costs nothing any more. The rate it already has changes nothing.
func (s *Store) SetCloudRate(node, provider string, at time.Time, hourly float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current float64
	switch err := tx.QueryRow(`SELECT hourly_usd FROM cloud_spend WHERE node_id = ? AND ended_at = 0`, node).Scan(&current); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	}
	if current == hourly {
		return nil
	}
	now := at.UTC().UnixNano()
	if _, err := tx.Exec(`UPDATE cloud_spend SET ended_at = MAX(started_at, ?) WHERE node_id = ? AND ended_at = 0`, now, node); err != nil {
		return err
	}
	if hourly > 0 {
		if _, err := tx.Exec(`INSERT INTO cloud_spend(node_id, provider, started_at, hourly_usd) VALUES (?, ?, ?, ?)
			ON CONFLICT(node_id, started_at) DO UPDATE SET ended_at = 0, hourly_usd = excluded.hourly_usd`, node, provider, now, hourly); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM cloud_spend WHERE ended_at > 0 AND ended_at < ?`, at.Add(-cloudSpendKept).UTC().UnixNano()); err != nil {
		return err
	}
	return tx.Commit()
}

// ListCloudSpend returns the spans that go on or ended after since.
func (s *Store) ListCloudSpend(since time.Time) ([]CloudSpend, error) {
	rows, err := s.roDB().Query(`SELECT node_id, provider, started_at, ended_at, hourly_usd FROM cloud_spend WHERE ended_at = 0 OR ended_at > ?`, since.UTC().UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudSpend
	for rows.Next() {
		var c CloudSpend
		var start, end int64
		if err := rows.Scan(&c.NodeID, &c.Provider, &start, &end, &c.HourlyUSD); err != nil {
			return nil, err
		}
		c.Start = time.Unix(0, start).UTC()
		if end > 0 {
			c.End = time.Unix(0, end).UTC()
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
