package authn

import (
	"context"
	"errors"
	"time"
)

type Principal struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	Scopes    []string  `json:"scopes,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

type Authenticator interface {
	Authenticate(ctx context.Context, credential string) (Principal, error)
}

var ErrInvalidCredential = errors.New("invalid credential")

type StaticAuthenticator struct {
	Credentials map[string]Principal
}

func (a StaticAuthenticator) Authenticate(_ context.Context, credential string) (Principal, error) {
	principal, ok := a.Credentials[credential]
	if !ok {
		return Principal{}, ErrInvalidCredential
	}
	return principal, nil
}
