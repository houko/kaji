//go:build !js

package store

import (
	"database/sql"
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
	// Provision is the image layer whose tools have to be installed, because the machine starts from plain Ubuntu.
	Provision     string `json:"provision,omitempty"`
	ProvisionDone bool   `json:"provisionDone,omitempty"`
	// TokenQuotaUSD limits the node's EveryAPI token; 0 means that it gets none. TokenRequested is saved before the token exists and cleared once it is revoked; TokenDone is whether the node had its one chance to get it.
	TokenQuotaUSD  float64 `json:"tokenQuotaUsd,omitempty"`
	TokenRequested bool    `json:"tokenRequested,omitempty"`
	TokenDone      bool    `json:"tokenDone,omitempty"`
	// Prepared is set once the node has its tools, keys and projects, so that a machine that was only stopped gets none of them again.
	Prepared bool `json:"prepared,omitempty"`
	// Layers lists, separated by spaces, the image layers that were installed later for the work of other projects.
	Layers string `json:"layers,omitempty"`
	// DeployRepos lists, separated by spaces, the GitHub repositories that may hold the node's deploy key; until they are gone the record stays.
	DeployRepos string `json:"deployRepos,omitempty"`
	// Failure is why the node did not come up or was lost; it stays when the machine is gone.
	Failure string `json:"failure,omitempty"`
	// CheckedAt is the last answer about the node's activity.
	CheckedAt time.Time `json:"checkedAt,omitzero"`
}

func (s *Store) migrateCloudNodes() error {
	if _, err := s.db.Exec(cloudNodesSchema + cloudSpendSchema); err != nil {
		return err
	}
	return s.importCloudCharges()
}

// SaveCloudNode inserts or replaces one node.
func (s *Store) SaveCloudNode(rec CloudNodeRecord) error {
	pb, b, err := encodePooledJSON(&rec)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stmts != nil && s.stmts.upsertCloudNode != nil {
		_, err = s.stmts.upsertCloudNode.Exec(rec.Node.ID, bytesToString(b), time.Now().UTC().UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO cloud_nodes(id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, rec.Node.ID, bytesToString(b), time.Now().UTC().UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateCloudNodes()
	}
	return err
}

// DeleteCloudNode removes a node whose machine is gone.
func (s *Store) DeleteCloudNode(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.stmts != nil && s.stmts.deleteCloudNode != nil {
		_, err = s.stmts.deleteCloudNode.Exec(id)
	} else {
		_, err = s.db.Exec(`DELETE FROM cloud_nodes WHERE id = ?`, id)
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateCloudNodes()
	}
	return err
}

// ListCloudNodes returns every node, oldest first.
func (s *Store) ListCloudNodes() ([]CloudNodeRecord, error) {
	var cacheGen uint64
	if s.cache != nil {
		if cached, hit, gen := s.cache.getCloudNodes(); hit {
			return cached, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listCloudNodes != nil {
		rows, err = s.stmts.listCloudNodes.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT data FROM cloud_nodes ORDER BY rowid`)
	}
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
		if err := json.Unmarshal(stringBytes(data), &rec); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setCloudNodes(cacheGen, out)
	}
	return out, nil
}
