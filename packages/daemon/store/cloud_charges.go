//go:build !js

package store

import "time"

// What the machines of this daemon cost, one row each. A row outlives its node, since a destroyed machine still counts against the budget of its day.
const cloudChargesSchema = `
CREATE TABLE IF NOT EXISTS cloud_charges (
	node_id TEXT PRIMARY KEY,
	provider TEXT NOT NULL,
	hourly_usd REAL NOT NULL,
	started_at INTEGER NOT NULL,
	ended_at INTEGER NOT NULL DEFAULT 0
);
`

// CloudCharge is the time for which a machine costs money.
type CloudCharge struct {
	NodeID    string
	Provider  string
	HourlyUSD float64
	StartedAt time.Time
	// EndedAt is zero while the machine may exist.
	EndedAt time.Time
}

// SaveCloudCharge inserts or replaces the charge of one node.
func (s *Store) SaveCloudCharge(c CloudCharge) error {
	var ended int64
	if !c.EndedAt.IsZero() {
		ended = c.EndedAt.UnixNano()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT OR REPLACE INTO cloud_charges(node_id, provider, hourly_usd, started_at, ended_at) VALUES (?, ?, ?, ?, ?)`,
		c.NodeID, c.Provider, c.HourlyUSD, c.StartedAt.UnixNano(), ended)
	return err
}

// ListCloudCharges returns the charges that had not ended at a time, and deletes the older ones.
func (s *Store) ListCloudCharges(since time.Time) ([]CloudCharge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM cloud_charges WHERE ended_at != 0 AND ended_at < ?`, since.UnixNano()); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT node_id, provider, hourly_usd, started_at, ended_at FROM cloud_charges ORDER BY started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudCharge
	for rows.Next() {
		var c CloudCharge
		var started, ended int64
		if err := rows.Scan(&c.NodeID, &c.Provider, &c.HourlyUSD, &started, &ended); err != nil {
			return nil, err
		}
		c.StartedAt = time.Unix(0, started).UTC()
		if ended != 0 {
			c.EndedAt = time.Unix(0, ended).UTC()
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
