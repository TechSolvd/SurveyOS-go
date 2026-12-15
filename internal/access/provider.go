// Package access owns employee authentication and local authorization.
package access

import (
	"context"
	"errors"
)

// Identity is the verified external identity. Resolve its exact pair to a
// local account before granting any application access.
type Identity struct {
	Issuer, Subject string
	MFA             bool
}

// Provider authenticates a browser login. The caller binds state, nonce and
// the PKCE verifier to the browser and consumes that binding before Exchange.
type Provider interface {
	AuthorizationURL(state, nonce, challenge string) string
	Exchange(ctx context.Context, code, verifier, nonce string) (Identity, error)
}

// Authentication errors intentionally exclude remote responses and tokens.
var (
	ErrRejected    = errors.New("authentication rejected")
	ErrUnavailable = errors.New("authentication unavailable")
)
