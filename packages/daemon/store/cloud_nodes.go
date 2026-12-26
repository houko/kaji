//go:build !js

package store

import (
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Machines this daemon created in a cloud, one row each. A row is written before the machine is requested and removed after the provider reports it gone, so no machine keeps costing money unnoticed.
const cloudNodesSchema = `
CREATE TABLE IF NOT EXISTS cloud_nodes (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// CloudNodeRecord is one node with what only the daemon needs to know about it.
type CloudNodeRecord struct {
	Node protocol.CloudNode `json:"node"`
	// Image is the provider's image, chosen with the quote so that a repeated create request is identical.
	Image string `json:"image,omitempty"`
	// RequestedAt is when the machine was last requested; Seen is whether the provider listed it since.
	RequestedAt time.Time `json:"requestedAt,omitzero"`
	Seen        bool      `json:"seen,omitempty"`
	SetupDone   bool      `json:"setupDone,omitempty"`
	// Failure is why the node did not come up or was lost; it stays when the machine is gone.
	Failure string `json:"failure,omitempty"`
	// CheckedAt is the last answer about the node's activity.
	CheckedAt time.Time `json:"checkedAt,omitzero"`
}

func (s *Store) migrateCloudNodes() error {
	_, err := s.db.Exec(cloudNodesSchema)
	return err
}

// SaveCloudNode inserts or replaces one node.
func (s *Store) SaveCloudNode(rec CloudNodeRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO cloud_nodes(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, rec.Node.ID, string(b), time.Now().UTC().UnixNano())
	return err
}

// DeleteCloudNode removes a node whose machine is gone.
func (s *Store) DeleteCloudNode(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM cloud_nodes WHERE id = ?`, id)
	return err
}

// ListCloudNodes returns every node, oldest first.
func (s *Store) ListCloudNodes() ([]CloudNodeRecord, error) {
	rows, err := s.db.Query(`SELECT data FROM cloud_nodes ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudNodeRecord
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var rec CloudNodeRecord
		if err := json.Unmarshal([]byte(data), &rec); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
