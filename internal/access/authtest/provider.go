// Package authtest supplies an in-process provider for synthetic tests only.
package authtest

import (
	"context"
	"net/url"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

// Provider preserves the supplied assurance level so tests can simulate
// weak authentication. It has no configuration or network dependencies.
type Provider struct {
	Code     string
	Identity access.Identity
}

func (Provider) AuthorizationURL(state, nonce, challenge string) string {
	params := url.Values{
		"state": {state}, "nonce": {nonce},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	return "https://login.example.invalid/authorize?" + params.Encode()
}

func (p Provider) Exchange(_ context.Context, code, verifier, nonce string) (access.Identity, error) {
	if code == "" || code != p.Code || verifier == "" || nonce == "" {
		return access.Identity{}, access.ErrRejected
	}
	return p.Identity, nil
}
