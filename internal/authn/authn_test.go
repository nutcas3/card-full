package authn_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"full_card/internal/authn"
	"full_card/internal/database"
	"full_card/internal/testutil"
)

func newDB(t *testing.T) database.Service {
	t.Helper()
	db := database.NewWithDSN(testutil.StartPostgres(t))
	t.Cleanup(func() { _ = db.Close() })
	if err := database.RunMigrations(context.Background(), db, "../../migrations"); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	return db
}

func TestAPIKeyAuthenticationLifecycle(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()
	authenticator := authn.NewAPIKeyAuthenticator(db.DB())
	if _, err := authn.CreateKey(ctx, db.DB(), "operations-service", "secret-key-material-1", []string{"operations"}, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	principal, err := authenticator.Authenticate(ctx, "secret-key-material-1")
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if principal.Name != "operations-service" || len(principal.Roles) != 1 || principal.Roles[0] != "operations" {
		t.Fatalf("principal = %+v", principal)
	}
	if _, err := authenticator.Authenticate(ctx, "wrong-key"); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v, want invalid key", err)
	}
	if _, err := authenticator.Authenticate(ctx, ""); !errors.Is(err, authn.ErrUnauthenticated) {
		t.Fatalf("err = %v, want unauthenticated", err)
	}
}

func TestExpiredKeyIsRejected(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()
	past := time.Now().Add(-time.Hour)
	if _, err := authn.CreateKey(ctx, db.DB(), "expired", "expired-key", []string{"operations"}, &past); err != nil {
		t.Fatalf("create key: %v", err)
	}
	authenticator := authn.NewAPIKeyAuthenticator(db.DB())
	if _, err := authenticator.Authenticate(ctx, "expired-key"); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v, want invalid key for expired credential", err)
	}
}

func TestPlaintextKeyIsNeverStored(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()
	if _, err := authn.CreateKey(ctx, db.DB(), "svc", "plaintext-secret", []string{"admin"}, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	var hash string
	if err := db.DB().QueryRowContext(ctx, `SELECT key_hash FROM api_keys WHERE name = 'svc'`).Scan(&hash); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if hash == "plaintext-secret" || len(hash) != 64 {
		t.Fatalf("stored hash = %q — plaintext must never be stored", hash)
	}
}

func TestStaticAuthenticator(t *testing.T) {
	authenticator := authn.StaticAuthenticator{Credentials: map[string]authn.Principal{
		"dev-key": {KeyID: "1", Name: "dev", Roles: []string{"admin"}},
	}}
	principal, err := authenticator.Authenticate(context.Background(), "dev-key")
	if err != nil || principal.Name != "dev" {
		t.Fatalf("principal = %+v err = %v", principal, err)
	}
	if _, err := authenticator.Authenticate(context.Background(), "bad"); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v", err)
	}
}
