//go:build !js

package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

const secretsSchema = `
CREATE TABLE IF NOT EXISTS secrets (
	id TEXT PRIMARY KEY,
	scope TEXT NOT NULL,
	scope_id TEXT NOT NULL,
	name TEXT NOT NULL,
	nonce BLOB NOT NULL,
	ciphertext BLOB NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE(scope, scope_id, name)
);
`

func (s *Store) migrateSecrets() error {
	_, err := s.db.Exec(secretsSchema)
	return err
}

// SecretRow is one encrypted secret as stored: the pkg/daemon/secrets service seals and opens Ciphertext, the store never sees a value.
type SecretRow struct {
	ID         string
	Scope      string
	ScopeID    string
	Name       string
	Nonce      []byte
	Ciphertext []byte
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// UpsertSecret stores a secret's sealed value, replacing the value of the secret of the same scope and name, and returns the row as stored.
func (s *Store) UpsertSecret(r SecretRow) (SecretRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	r.ID = "sec-" + uuid.NewString()[:8]
	r.CreatedAt, r.UpdatedAt = now, now
	var created int64
	err := s.db.QueryRow(`
		INSERT INTO secrets(id, scope, scope_id, name, nonce, ciphertext, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope, scope_id, name) DO UPDATE SET nonce=excluded.nonce, ciphertext=excluded.ciphertext, updated_at=excluded.updated_at
		RETURNING id, created_at
	`, r.ID, r.Scope, r.ScopeID, r.Name, r.Nonce, r.Ciphertext, now.UnixNano(), now.UnixNano()).Scan(&r.ID, &created)
	r.CreatedAt = time.Unix(0, created).UTC()
	if err == nil && s.cache != nil {
		s.cache.invalidateSecretsScope(r.Scope, r.ScopeID)
	}
	return r, err
}

// ListSecrets returns the sealed secrets of one scope ordered by name.
func (s *Store) ListSecrets(scope, scopeID string) ([]SecretRow, error) {
	var cacheGen uint64
	if s.cache != nil {
		if cached, hit, gen := s.cache.getSecrets(scope, scopeID); hit {
			return cached, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listSecrets != nil {
		rows, err = s.stmts.listSecrets.Query(scope, scopeID)
	} else {
		rows, err = s.roDB().Query(`SELECT id, scope, scope_id, name, nonce, ciphertext, created_at, updated_at FROM secrets WHERE scope = ? AND scope_id = ? ORDER BY name ASC`, scope, scopeID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretRow
	var r SecretRow
	var created, updated int64
	scanArgs := []any{&r.ID, &r.Scope, &r.ScopeID, &r.Name, &r.Nonce, &r.Ciphertext, &created, &updated}
	for rows.Next() {
		r = SecretRow{}
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		r.CreatedAt = time.Unix(0, created).UTC()
		r.UpdatedAt = time.Unix(0, updated).UTC()
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setSecrets(scope, scopeID, cacheGen, out)
	}
	return out, nil
}

// GetSecret returns a single sealed secret row if present.
func (s *Store) GetSecret(scope, scopeID, name string) (SecretRow, bool, error) {
	if s.cache != nil {
		if cached, hit, _ := s.cache.getSecrets(scope, scopeID); hit {
			for i := range cached {
				if cached[i].Name == name {
					return cached[i], true, nil
				}
			}
			return SecretRow{}, false, nil
		}
	}
	var r SecretRow
	var created, updated int64
	var err error
	if s.stmts != nil && s.stmts.getSecret != nil {
		err = s.stmts.getSecret.QueryRow(scope, scopeID, name).Scan(&r.ID, &r.Scope, &r.ScopeID, &r.Name, &r.Nonce, &r.Ciphertext, &created, &updated)
	} else {
		err = s.roDB().QueryRow(
			`SELECT id, scope, scope_id, name, nonce, ciphertext, created_at, updated_at FROM secrets WHERE scope = ? AND scope_id = ? AND name = ?`,
			scope, scopeID, name,
		).Scan(&r.ID, &r.Scope, &r.ScopeID, &r.Name, &r.Nonce, &r.Ciphertext, &created, &updated)
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return SecretRow{}, false, nil
		}
		return SecretRow{}, false, err
	}
	r.CreatedAt = time.Unix(0, created).UTC()
	r.UpdatedAt = time.Unix(0, updated).UTC()
	return r, true, nil
}

// DeleteSecret removes a secret and reports whether it existed.
func (s *Store) DeleteSecret(scope, scopeID, name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM secrets WHERE scope = ? AND scope_id = ? AND name = ?`, scope, scopeID, name)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err == nil && n > 0 && s.cache != nil {
		s.cache.invalidateSecretsScope(scope, scopeID)
	}
	return n > 0, err
}
