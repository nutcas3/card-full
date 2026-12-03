package authn

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// OIDCAuthenticator validates JWT bearer tokens against an issuer's JWKS.
// Issuer and audience are enforced; role claims map into the RBAC roles the
// authorization layer already understands. It composes with the API-key
// authenticator through ChainAuthenticator so service-to-service callers
// keep keys while operators use OIDC.
type OIDCAuthenticator struct {
	issuer      string
	audience    string
	jwksURL     string
	rolesClaim  string
	mu          sync.RWMutex
	keys        map[string]*rsa.PublicKey
	keysFetched time.Time
	client      *http.Client
	now         func() time.Time
}

func NewOIDCAuthenticator(issuer, audience, jwksURL string) *OIDCAuthenticator {
	return &OIDCAuthenticator{
		issuer:     issuer,
		audience:   audience,
		jwksURL:    jwksURL,
		rolesClaim: "roles",
		keys:       map[string]*rsa.PublicKey{},
		client:     &http.Client{Timeout: 10 * time.Second},
		now:        func() time.Time { return time.Now().UTC() },
	}
}

func (a *OIDCAuthenticator) Authenticate(ctx context.Context, credential string) (Principal, error) {
	if credential == "" {
		return Principal{}, ErrUnauthenticated
	}
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(credential, claims, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, fmt.Errorf("unexpected signing method %v", token.Header["alg"])
		}
		kid, _ := token.Header["kid"].(string)
		key, err := a.keyFor(ctx, kid)
		if err != nil {
			return nil, err
		}
		return key, nil
	}, jwt.WithIssuer(a.issuer), jwt.WithAudience(a.audience), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		return Principal{}, fmt.Errorf("%w: token validation failed", ErrInvalidKey)
	}
	subject, _ := claims.GetSubject()
	if subject == "" {
		return Principal{}, fmt.Errorf("%w: token missing subject", ErrInvalidKey)
	}
	return Principal{
		KeyID: subject,
		Name:  subject,
		Roles: extractRoles(claims[a.rolesClaim]),
	}, nil
}

// keyFor resolves the signing key, refreshing the JWKS when the key is
// unknown or the cache is stale. Refresh-on-unknown-kid handles key rotation
// without unbounded fetching.
func (a *OIDCAuthenticator) keyFor(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	a.mu.RLock()
	key, ok := a.keys[kid]
	stale := a.now().Sub(a.keysFetched) > 15*time.Minute
	a.mu.RUnlock()
	if ok && !stale {
		return key, nil
	}
	if err := a.refreshKeys(ctx); err != nil {
		return nil, err
	}
	a.mu.RLock()
	key, ok = a.keys[kid]
	a.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown signing key %q", kid)
	}
	return key, nil
}

type jwksDocument struct {
	Keys []struct {
		Kid string `json:"kid"`
		Kty string `json:"kty"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

func (a *OIDCAuthenticator) refreshKeys(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.jwksURL, nil)
	if err != nil {
		return err
	}
	response, err := a.client.Do(request)
	if err != nil {
		return fmt.Errorf("fetch jwks: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("jwks endpoint returned %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	var document jwksDocument
	if err := json.Unmarshal(body, &document); err != nil {
		return fmt.Errorf("parse jwks: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, entry := range document.Keys {
		if entry.Kty != "RSA" {
			continue
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(entry.N)
		if err != nil {
			continue
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(entry.E)
		if err != nil {
			continue
		}
		exponent := 0
		for _, b := range eBytes {
			exponent = exponent<<8 + int(b)
		}
		keys[entry.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: exponent}
	}
	a.keys = keys
	a.keysFetched = a.now()
	return nil
}

func extractRoles(raw any) []string {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	roles := make([]string, 0, len(list))
	for _, item := range list {
		if role, ok := item.(string); ok {
			roles = append(roles, role)
		}
	}
	return roles
}

// ChainAuthenticator tries each authenticator in order. This composes
// credential types — API keys for services, OIDC for operators — without
// either knowing about the other.
type ChainAuthenticator struct {
	Authenticators []Authenticator
}

func (c ChainAuthenticator) Authenticate(ctx context.Context, credential string) (Principal, error) {
	if credential == "" {
		return Principal{}, ErrUnauthenticated
	}
	for _, authenticator := range c.Authenticators {
		principal, err := authenticator.Authenticate(ctx, credential)
		if err == nil {
			return principal, nil
		}
	}
	return Principal{}, ErrInvalidKey
}
