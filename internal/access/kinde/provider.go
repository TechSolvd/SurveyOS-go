// Package kinde adapts a configured workforce tenant to the employee login contract.
package kinde

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Provider exchanges browser codes at the issuer and retains no employee tokens.
type Provider struct {
	config   oauth2.Config
	client   *http.Client
	verifier *oidc.IDTokenVerifier
}

var _ access.Provider = (*Provider)(nil)

// New discovers the trusted issuer once, using operator configuration only.
// The callback must be the exact registered HTTPS endpoint.
func New(ctx context.Context, issuer, clientID, clientSecret, callback string) (*Provider, error) {
	return newProvider(ctx, issuer, clientID, clientSecret, callback, http.DefaultTransport)
}

func endpointHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") {
		return ""
	}
	return u.Host
}

func newProvider(ctx context.Context, issuer, clientID, clientSecret, callback string, transport http.RoundTripper) (*Provider, error) {
	host := endpointHost(issuer)
	if host == "" || endpointHost(callback) == "" || strings.TrimSpace(clientID) == "" || strings.TrimSpace(clientSecret) == "" {
		return nil, errors.New("invalid Kinde configuration")
	}
	client := &http.Client{
		Transport:     transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	discovery, err := oidc.NewProvider(oidc.ClientContext(ctx, client), issuer)
	if err != nil {
		return nil, access.ErrUnavailable
	}
	var endpoints oidc.ProviderConfig
	if err := discovery.Claims(&endpoints); err != nil || endpoints.IssuerURL != issuer ||
		endpointHost(endpoints.AuthURL) != host || endpointHost(endpoints.TokenURL) != host ||
		endpointHost(endpoints.JWKSURL) != host {
		return nil, errors.New("invalid Kinde discovery endpoints")
	}

	// Send the secret once over the back channel. Do not retry a one-time
	// code to guess a different client authentication method.
	endpoint := discovery.Endpoint()
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	return &Provider{
		client: client,
		config: oauth2.Config{
			ClientID: clientID, ClientSecret: clientSecret, RedirectURL: callback,
			Scopes: []string{oidc.ScopeOpenID}, Endpoint: endpoint,
		},
		verifier: discovery.Verifier(&oidc.Config{ClientID: clientID, SupportedSigningAlgs: []string{oidc.RS256}}),
	}, nil
}

// AuthorizationURL starts code flow using a caller-generated S256 challenge.
// Require MFA in the tenant and independently verify the resulting assurance.
func (p *Provider) AuthorizationURL(state, nonce, challenge string) string {
	return p.config.AuthCodeURL(state, oidc.Nonce(nonce),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
		oauth2.SetAuthURLParam("code_challenge", challenge))
}

// Exchange validates the signed ID token. Provider roles and profile fields
// never cross the authentication boundary.
func (p *Provider) Exchange(ctx context.Context, code, verifier, nonce string) (access.Identity, error) {
	if code == "" || verifier == "" || nonce == "" {
		return access.Identity{}, access.ErrRejected
	}
	ctx = oidc.ClientContext(ctx, p.client)
	token, err := p.config.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		var remote *oauth2.RetrieveError
		if errors.As(err, &remote) && remote.ErrorCode == "invalid_grant" {
			return access.Identity{}, access.ErrRejected
		}
		return access.Identity{}, access.ErrUnavailable
	}

	raw, _ := token.Extra("id_token").(string)
	id, err := p.verifier.Verify(ctx, raw)
	// go-oidc v3.22 flattens the key-set error with %v. Match only its
	// retrieval failure prefix, never propagate upstream response text.
	// All other verification failures still reject the identity.
	if err != nil && strings.HasPrefix(err.Error(), "failed to verify signature: fetching keys ") {
		return access.Identity{}, access.ErrUnavailable
	}
	if err != nil || id.Nonce != nonce || strings.TrimSpace(id.Subject) == "" || !p.acceptsClaims(id) {
		return access.Identity{}, access.ErrRejected
	}
	return access.Identity{Issuer: id.Issuer, Subject: id.Subject, MFA: true}, nil
}

func (p *Provider) acceptsClaims(id *oidc.IDToken) bool {
	var claims struct {
		Assurance       string          `json:"acr"`
		AuthorizedParty json.RawMessage `json:"azp"`
	}
	if err := id.Claims(&claims); err != nil || (claims.Assurance != "mfa" && claims.Assurance != "phr") {
		return false
	}
	// The verifier checks audience membership. We trust only the one
	// workforce client and check the authorized party whenever supplied.
	if len(id.Audience) != 1 || id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(time.Minute)) || !id.IssuedAt.Before(id.Expiry) {
		return false
	}
	if claims.AuthorizedParty == nil {
		return true
	}
	var party string
	return json.Unmarshal(claims.AuthorizedParty, &party) == nil && party == p.config.ClientID
}
