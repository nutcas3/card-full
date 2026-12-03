// Package authn authenticates API callers into principals. The Authenticator
// port isolates credential verification so additional implementations
// (JWT/OIDC) can be added without changing middleware or handlers.
package authn

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
)

var (
	ErrUnauthenticated = errors.New("authn: unauthenticated")
	ErrInvalidKey      = errors.New("authn: invalid api key")
)

// Principal is an authenticated caller with granted roles.
type Principal struct {
	KeyID string   `json:"key_id"`
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
}

// Authenticator resolves credentials into a principal. Implementations must
// reject expired, revoked, and unknown credentials uniformly so error
// responses do not reveal which failure occurred.
type Authenticator interface {
	Authenticate(ctx context.Context, credential string) (Principal, error)
}

// APIKeyAuthenticator validates opaque API keys against the credential
// store using constant-time hash comparison.
type APIKeyAuthenticator struct {
	db *bun.DB
}

func NewAPIKeyAuthenticator(db *bun.DB) *APIKeyAuthenticator {
	return &APIKeyAuthenticator{db: db}
}

func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (a *APIKeyAuthenticator) Authenticate(ctx context.Context, credential string) (Principal, error) {
	if credential == "" {
		return Principal{}, ErrUnauthenticated
	}
	candidateHash := HashKey(credential)
	rows, err := a.db.QueryContext(ctx, `SELECT id::text, name, roles, key_hash, expires_at FROM api_keys WHERE status = 'ACTIVE'`)
	if err != nil {
		return Principal{}, fmt.Errorf("lookup api keys: %w", err)
	}
	defer rows.Close()
	// Scan all active keys with constant-time comparison per row: lookup by
	// hash in SQL would be timing-safe too, but scanning avoids leaking
	// existence through query timing differences on partial matches.
	for rows.Next() {
		var principal Principal
		var storedHash string
		var rolesJSON []byte
		var expiresAt sql.NullTime
		if err := rows.Scan(&principal.KeyID, &principal.Name, &rolesJSON, &storedHash, &expiresAt); err != nil {
			return Principal{}, err
		}
		if subtle.ConstantTimeCompare([]byte(storedHash), []byte(candidateHash)) != 1 {
			continue
		}
		if expiresAt.Valid && time.Now().UTC().After(expiresAt.Time) {
			return Principal{}, ErrInvalidKey
		}
		if err := json.Unmarshal(rolesJSON, &principal.Roles); err != nil {
			return Principal{}, fmt.Errorf("decode api key roles: %w", err)
		}
		_, _ = a.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = NOW() WHERE id = ?::uuid`, principal.KeyID)
		return principal, nil
	}
	if err := rows.Err(); err != nil {
		return Principal{}, err
	}
	return Principal{}, ErrInvalidKey
}

// StaticAuthenticator resolves fixed credentials for tests and local
// development. Production wiring uses APIKeyAuthenticator or OIDC.
type StaticAuthenticator struct {
	Credentials map[string]Principal
}

func (a StaticAuthenticator) Authenticate(_ context.Context, credential string) (Principal, error) {
	principal, ok := a.Credentials[credential]
	if !ok {
		return Principal{}, ErrInvalidKey
	}
	return principal, nil
}

// CreateKey stores a new active credential and returns its id. The plaintext
// key is never stored — only the hash — so lost keys cannot be recovered,
// only rotated.
func CreateKey(ctx context.Context, db *bun.DB, name, plaintextKey string, roles []string, expiresAt *time.Time) (string, error) {
	if name == "" || plaintextKey == "" {
		return "", fmt.Errorf("%w: name and key are required", ErrInvalidKey)
	}
	rolesJSON, err := json.Marshal(roles)
	if err != nil {
		return "", err
	}
	var id string
	var expiry any
	if expiresAt != nil {
		expiry = *expiresAt
	}
	err = db.QueryRowContext(ctx, `
		INSERT INTO api_keys (name, key_hash, roles, expires_at) VALUES (?, ?, ?::jsonb, ?) RETURNING id::text`,
		name, HashKey(plaintextKey), string(rolesJSON), expiry).Scan(&id)
	return id, err
}
