//go:build !js

package store

import (
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const mcpServersSchema = `
CREATE TABLE IF NOT EXISTS mcp_servers (
	scope TEXT NOT NULL,
	scope_id TEXT NOT NULL,
	name TEXT NOT NULL,
	disabled INTEGER NOT NULL,
	config TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY(scope, scope_id, name)
);
`

func (s *Store) migrateMcpServers() error {
	_, err := s.db.Exec(mcpServersSchema)
	return err
}

// SaveMcpServer adds a shared MCP server or replaces the one of the same scope and name.
func (s *Store) SaveMcpServer(srv protocol.SharedMcpServer) (protocol.SharedMcpServer, error) {
	config, err := json.Marshal(srv.Config)
	if err != nil {
		return srv, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	srv.UpdatedAt = time.Now().UTC()
	_, err = s.db.Exec(`
		INSERT INTO mcp_servers(scope, scope_id, name, disabled, config, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope, scope_id, name) DO UPDATE SET disabled=excluded.disabled, config=excluded.config, updated_at=excluded.updated_at
	`, srv.Scope, srv.ScopeID, srv.Name, srv.Disabled, string(config), srv.UpdatedAt.UnixNano())
	return srv, err
}

// ListMcpServers returns the shared MCP servers of one scope ordered by name.
func (s *Store) ListMcpServers(scope protocol.SecretScope, scopeID string) ([]protocol.SharedMcpServer, error) {
	rows, err := s.db.Query(`SELECT name, disabled, config, updated_at FROM mcp_servers WHERE scope = ? AND scope_id = ? ORDER BY name ASC`, scope, scopeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.SharedMcpServer{}
	for rows.Next() {
		srv := protocol.SharedMcpServer{Scope: scope, ScopeID: scopeID}
		var config string
		var updated int64
		if err := rows.Scan(&srv.Name, &srv.Disabled, &config, &updated); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(config), &srv.Config); err != nil {
			return nil, err
		}
		srv.UpdatedAt = time.Unix(0, updated).UTC()
		out = append(out, srv)
	}
	return out, rows.Err()
}

// DeleteMcpServer removes a shared MCP server and reports whether it existed.
func (s *Store) DeleteMcpServer(scope protocol.SecretScope, scopeID, name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM mcp_servers WHERE scope = ? AND scope_id = ? AND name = ?`, scope, scopeID, name)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
