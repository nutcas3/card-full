package authn_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"full_card/internal/authn"
)

type oidcFixture struct {
	authenticator *authn.OIDCAuthenticator
	key           *rsa.PrivateKey
	server        *httptest.Server
}

func newOIDCFixture(t *testing.T) oidcFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		document := map[string]any{"keys": []map[string]any{{
			"kid": "test-key-1",
			"kty": "RSA",
			"n":   base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes()),
		}}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(document)
	}))
	t.Cleanup(server.Close)
	return oidcFixture{
		authenticator: authn.NewOIDCAuthenticator("https://issuer.example.com", "full-card-api", server.URL),
		key:           key,
		server:        server,
	}
}

func signToken(t *testing.T, key *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "test-key-1"
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func validClaims() jwt.MapClaims {
	return jwt.MapClaims{
		"iss":   "https://issuer.example.com",
		"aud":   "full-card-api",
		"sub":   "operator-42",
		"exp":   time.Now().Add(time.Hour).Unix(),
		"roles": []any{"operations"},
	}
}

func TestOIDCValidTokenAuthenticates(t *testing.T) {
	f := newOIDCFixture(t)
	principal, err := f.authenticator.Authenticate(context.Background(), signToken(t, f.key, validClaims()))
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if principal.Name != "operator-42" || len(principal.Roles) != 1 || principal.Roles[0] != "operations" {
		t.Fatalf("principal = %+v", principal)
	}
}

func TestOIDCRejectsWrongIssuer(t *testing.T) {
	f := newOIDCFixture(t)
	claims := validClaims()
	claims["iss"] = "https://evil.example.com"
	if _, err := f.authenticator.Authenticate(context.Background(), signToken(t, f.key, claims)); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v, want invalid key", err)
	}
}

func TestOIDCRejectsWrongAudience(t *testing.T) {
	f := newOIDCFixture(t)
	claims := validClaims()
	claims["aud"] = "other-api"
	if _, err := f.authenticator.Authenticate(context.Background(), signToken(t, f.key, claims)); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v", err)
	}
}

func TestOIDCRejectsExpiredToken(t *testing.T) {
	f := newOIDCFixture(t)
	claims := validClaims()
	claims["exp"] = time.Now().Add(-time.Hour).Unix()
	if _, err := f.authenticator.Authenticate(context.Background(), signToken(t, f.key, claims)); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v", err)
	}
}

func TestOIDCRejectsWrongSignature(t *testing.T) {
	f := newOIDCFixture(t)
	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := f.authenticator.Authenticate(context.Background(), signToken(t, otherKey, validClaims())); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v — token signed with wrong key must be rejected", err)
	}
}

func TestOIDCRejectsUnknownKeyID(t *testing.T) {
	f := newOIDCFixture(t)
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, validClaims())
	token.Header["kid"] = "unknown-key"
	signed, err := token.SignedString(f.key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if _, err := f.authenticator.Authenticate(context.Background(), signed); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v", err)
	}
}

func TestChainAuthenticatorComposesCredentials(t *testing.T) {
	f := newOIDCFixture(t)
	chain := authn.ChainAuthenticator{Authenticators: []authn.Authenticator{
		authn.StaticAuthenticator{Credentials: map[string]authn.Principal{"svc-key": {KeyID: "1", Name: "service", Roles: []string{"operations"}}}},
		f.authenticator,
	}}
	// api key credential resolves through the first authenticator
	principal, err := chain.Authenticate(context.Background(), "svc-key")
	if err != nil || principal.Name != "service" {
		t.Fatalf("api key principal = %+v err = %v", principal, err)
	}
	// jwt resolves through the second
	principal, err = chain.Authenticate(context.Background(), signToken(t, f.key, validClaims()))
	if err != nil || principal.Name != "operator-42" {
		t.Fatalf("oidc principal = %+v err = %v", principal, err)
	}
	// neither accepts garbage
	if _, err := chain.Authenticate(context.Background(), "garbage"); !errors.Is(err, authn.ErrInvalidKey) {
		t.Fatalf("err = %v", err)
	}
}
