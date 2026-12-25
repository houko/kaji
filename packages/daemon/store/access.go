//go:build !js

package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Access control persistence: principals (durable identities), their device credentials, and single-use pairing invitations. Secrets are stored only as SHA-256 digests; the plaintext is shown to the issuer once.

// ErrInvitationUnavailable is returned when an invitation token is unknown, expired, revoked, or already redeemed.
var ErrInvitationUnavailable = errors.New("pairing invitation is invalid, expired, or already used")

const accessSchema = `
CREATE TABLE IF NOT EXISTS access_principals (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS access_credentials (
	token_hash TEXT PRIMARY KEY,
	principal_id TEXT NOT NULL REFERENCES access_principals(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_access_credentials_principal ON access_credentials(principal_id);

CREATE TABLE IF NOT EXISTS access_invitations (
	id TEXT PRIMARY KEY,
	token_hash TEXT NOT NULL UNIQUE,
	data TEXT NOT NULL,
	expires_at INTEGER NOT NULL,
	used_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_access_invitations_active ON access_invitations(expires_at DESC) WHERE used_at IS NULL;
`

func (s *Store) migrateAccess() error {
	_, err := s.db.Exec(accessSchema)
	return err
}

// HashSecret returns the hex SHA-256 digest used to index credentials and invitations.
func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// CreateInvitation stores an invitation keyed by the digest of its secret token.
func (s *Store) CreateInvitation(inv protocol.PairingInvitation, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(inv)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO access_invitations(id, token_hash, data, expires_at) VALUES (?, ?, ?, ?)`,
		inv.ID, HashSecret(token), string(b), inv.ExpiresAt.UnixNano())
	return err
}

// ListInvitations returns unredeemed, unexpired invitations, newest first.
func (s *Store) ListInvitations(now time.Time) ([]protocol.PairingInvitation, error) {
	rows, err := s.roDB().Query(`SELECT data FROM access_invitations WHERE used_at IS NULL AND expires_at > ? ORDER BY expires_at DESC`, now.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.PairingInvitation{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var inv protocol.PairingInvitation
		if err := json.Unmarshal(raw, &inv); err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// RevokeInvitation deletes an invitation; it reports whether one existed.
func (s *Store) RevokeInvitation(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM access_invitations WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RedeemInvitation atomically consumes an invitation token and creates the principal and its credential. The invitation's permissions become the principal's grants.
func (s *Store) RedeemInvitation(token string, principal protocol.AccessPrincipal, credential string, now time.Time) (protocol.AccessPrincipal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return principal, err
	}
	defer func() { _ = tx.Rollback() }()

	var id, raw string
	err = tx.QueryRow(`SELECT id, data FROM access_invitations WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		HashSecret(token), now.UnixNano()).Scan(&id, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return principal, ErrInvitationUnavailable
	}
	if err != nil {
		return principal, err
	}
	var inv protocol.PairingInvitation
	if err := json.Unmarshal([]byte(raw), &inv); err != nil {
		return principal, err
	}
	res, err := tx.Exec(`UPDATE access_invitations SET used_at = ? WHERE id = ? AND used_at IS NULL`, now.UnixNano(), id)
	if err != nil {
		return principal, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return principal, ErrInvitationUnavailable
	}
	principal.Permissions = protocol.NormalizePermissions(inv.Permissions)
	principal.CreatedAt = now
	principal.InvitedBy = inv.CreatedBy
	if principal.Name == "" {
		principal.Name = inv.Label
	}
	b, err := json.Marshal(principal)
	if err != nil {
		return principal, err
	}
	if _, err := tx.Exec(`INSERT INTO access_principals(id, data, created_at) VALUES (?, ?, ?)`, principal.ID, string(b), now.UnixNano()); err != nil {
		return principal, err
	}
	if _, err := tx.Exec(`INSERT INTO access_credentials(token_hash, principal_id, created_at) VALUES (?, ?, ?)`, HashSecret(credential), principal.ID, now.UnixNano()); err != nil {
		return principal, err
	}
	if err := tx.Commit(); err != nil {
		return principal, err
	}
	if s.cache != nil {
		s.cache.setPrincipalForCred(credential, principal)
	}
	return principal, nil
}

// CreatePrincipal stores a principal issued directly (an outside MCP client) together with its bearer credential.
func (s *Store) CreatePrincipal(principal protocol.AccessPrincipal, credential string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	principal.Online = false
	b, err := json.Marshal(principal)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO access_principals(id, data, created_at) VALUES (?, ?, ?)`, principal.ID, string(b), principal.CreatedAt.UnixNano()); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO access_credentials(token_hash, principal_id, created_at) VALUES (?, ?, ?)`, HashSecret(credential), principal.ID, principal.CreatedAt.UnixNano()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.setPrincipalForCred(credential, principal)
	}
	return nil
}

// PrincipalForCredential resolves a device or MCP client credential to its principal.
func (s *Store) PrincipalForCredential(credential string) (protocol.AccessPrincipal, bool, error) {
	if s.cache != nil {
		if p, ok := s.cache.getPrincipalForCred(credential); ok {
			return p, true, nil
		}
	}
	var raw []byte
	var err error
	hash := HashSecret(credential)
	if s.stmts != nil && s.stmts.principalForCredential != nil {
		err = s.stmts.principalForCredential.QueryRow(hash).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT p.data FROM access_credentials c JOIN access_principals p ON p.id = c.principal_id WHERE c.token_hash = ?`, hash).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.AccessPrincipal{}, false, nil
	}
	if err != nil {
		return protocol.AccessPrincipal{}, false, err
	}
	var p protocol.AccessPrincipal
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, true, err
	}
	if s.cache != nil {
		s.cache.setPrincipalForCred(credential, p)
	}
	return p, true, nil
}

// GetPrincipal loads one principal by ID.
func (s *Store) GetPrincipal(id string) (protocol.AccessPrincipal, bool, error) {
	var raw []byte
	err := s.roDB().QueryRow(`SELECT data FROM access_principals WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.AccessPrincipal{}, false, nil
	}
	if err != nil {
		return protocol.AccessPrincipal{}, false, err
	}
	var p protocol.AccessPrincipal
	return p, true, json.Unmarshal(raw, &p)
}

// SavePrincipal updates an existing principal's stored record.
func (s *Store) SavePrincipal(p protocol.AccessPrincipal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.Online = false
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE access_principals SET data = ? WHERE id = ?`, string(b), p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("principal not found")
	}
	if s.cache != nil {
		s.cache.clearCredPrincipals()
	}
	return nil
}

// ListPrincipals returns every paired principal, oldest first.
func (s *Store) ListPrincipals() ([]protocol.AccessPrincipal, error) {
	rows, err := s.roDB().Query(`SELECT data FROM access_principals ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.AccessPrincipal{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p protocol.AccessPrincipal
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RevokePrincipal deletes a principal and, by cascade, all of its credentials.
func (s *Store) RevokePrincipal(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM access_credentials WHERE principal_id = ?`, id); err != nil {
		return false, err
	}
	res, err := tx.Exec(`DELETE FROM access_principals WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if s.cache != nil {
		s.cache.clearCredPrincipals()
	}
	return n > 0, nil
}
