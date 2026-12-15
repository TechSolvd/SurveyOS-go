package kinde

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/go-jose/go-jose/v4"
)

const (
	issuer   = "https://tenant.example.invalid"
	callback = "https://survey.example.invalid/auth/callback"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func response(t *testing.T, status int, v any) *http.Response {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b)))}
}

func metadata() map[string]string {
	return map[string]string{
		"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
		"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
	}
}

func TestDiscoveryTrust(t *testing.T) {
	for _, tc := range []struct{ field, value string }{
		{"issuer", issuer + "/"}, {"authorization_endpoint", "http://tenant.example.invalid/login"},
		{"token_endpoint", "https://foreign.example.invalid/token"},
		{"jwks_uri", "https://foreign.example.invalid/keys"},
		{"jwks_uri", ""}, {"authorization_endpoint", issuer + "/authorize?state=bad"},
	} {
		doc := metadata()
		doc[tc.field] = tc.value
		rt := roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != issuer+"/.well-known/openid-configuration" {
				t.Errorf("unexpected discovery request %s", r.URL)
			}
			return response(t, 200, doc), nil
		})
		if _, err := newProvider(t.Context(), issuer, "employee", "secret", callback, rt); err == nil {
			t.Errorf("accepted invalid metadata for %s", tc.field)
		}
	}
	for _, conf := range [][4]string{
		{"http://tenant.example.invalid", "employee", "secret", callback},
		{issuer, "", "secret", callback}, {issuer, "employee", "", callback},
		{issuer, "employee", "secret", "http://insecure.invalid/callback"},
		{issuer, "employee", "secret", callback + "#fragment"},
	} {
		rt := roundTrip(func(*http.Request) (*http.Response, error) {
			t.Fatal("discovery with unsafe config")
			return nil, nil
		})
		if _, err := newProvider(t.Context(), conf[0], conf[1], conf[2], conf[3], rt); err == nil {
			t.Error("invalid config accepted")
		}
	}
}

func TestEmployeeLogin(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var idToken string
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case issuer + "/.well-known/openid-configuration":
			return response(t, 200, metadata()), nil
		case issuer + "/keys":
			if err := r.Context().Err(); err != nil {
				t.Error("signing key fetch retained canceled startup context")
				return nil, err
			}
			return response(t, 200, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, Use: "sig", Algorithm: "RS256"}}}), nil
		case issuer + "/token":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			for field, want := range map[string]string{"grant_type": "authorization_code", "redirect_uri": callback, "code_verifier": "verifier", "client_id": "employee", "client_secret": "secret"} {
				if r.PostForm.Get(field) != want {
					t.Errorf("bad form field %s", field)
				}
			}
			switch r.PostForm.Get("code") {
			case "failure":
				return response(t, 503, "private"), nil
			case "expired":
				return response(t, 400, map[string]string{"error": "invalid_grant", "error_description": "private"}), nil
			case "redirect":
				res := response(t, 307, "private")
				res.Header.Set("Location", "https://foreign.example.invalid/token")
				return res, nil
			case "code":
				return response(t, 200, map[string]string{"access_token": "ignored", "id_token": idToken}), nil
			}
		}
		t.Errorf("unexpected request to %s", r.URL)
		return response(t, 400, nil), nil
	})
	startup, cancel := context.WithCancel(t.Context())
	p, err := newProvider(startup, issuer, "employee", "secret", callback, rt)
	cancel() // The server releases startup before the first key fetch.
	if err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(p.AuthorizationURL("state", "nonce", "challenge"))
	if err != nil {
		t.Fatal(err)
	}
	query := target.Query()
	target.RawQuery = ""
	if target.String() != issuer+"/authorize" || query.Has("client_secret") {
		t.Fatal("invalid authorization URL")
	}
	for k, want := range map[string]string{
		"client_id": "employee", "scope": "openid", "response_type": "code", "state": "state", "nonce": "nonce",
		"code_challenge": "challenge", "code_challenge_method": "S256", "redirect_uri": callback,
	} {
		if query.Get(k) != want {
			t.Errorf("authorization field %s differs", k)
		}
	}
	for _, tc := range []struct {
		name     string
		override map[string]any
		ok       bool
	}{
		{"mfa", nil, true},
		{"phr", map[string]any{"acr": "phr"}, true},
		{"valid azp", map[string]any{"azp": "employee"}, true},
		{"untrusted audience", map[string]any{"aud": []string{"employee", "extra"}, "azp": "employee"}, false},
		{"missing iat", map[string]any{"iat": nil}, false},
		{"future iat", map[string]any{"iat": time.Now().Add(30 * time.Minute).Unix()}, false},
		{"null azp", map[string]any{"azp": json.RawMessage("null")}, false},
		{"missing azp", map[string]any{"aud": []string{"employee", "extra"}}, false},
		{"wrong azp", map[string]any{"azp": "other"}, false},
		{"invalid azp", map[string]any{"azp": ""}, false},
		{"unverified key", nil, false}, {"wrong algorithm", nil, false},
		{"no assurance", map[string]any{"acr": nil, "amr": []string{"mfa"}}, false},
		{"weak assurance", map[string]any{"acr": "pwd"}, false},
		{"wrong audience", map[string]any{"aud": "other"}, false},
		{"wrong issuer", map[string]any{"iss": issuer + "/"}, false},
		{"expired", map[string]any{"exp": 1}, false},
		{"missing subject", map[string]any{"sub": ""}, false},
		{"different nonce", map[string]any{"nonce": "other"}, false},
		{"no nonce", map[string]any{"nonce": nil}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := map[string]any{"iss": issuer, "sub": "User-A", "nonce": "nonce", "aud": "employee", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "acr": "mfa", "roles": []string{"admin"}}
			for k, v := range tc.override {
				if v == nil {
					delete(claims, k)
				} else {
					claims[k] = v
				}
			}
			signingKey := jose.SigningKey{Algorithm: jose.RS256, Key: key}
			switch tc.name {
			case "unverified key":
				signingKey.Key = other
			case "wrong algorithm":
				signingKey.Algorithm = jose.RS512
			}
			idToken = sign(t, claims, signingKey)
			got, err := p.Exchange(t.Context(), "code", "verifier", "nonce")
			if tc.ok {
				if err != nil || got != (access.Identity{Issuer: issuer, Subject: "User-A", MFA: true}) {
					t.Fatalf("identity %v, err %v", got, err)
				}
			} else if err != access.ErrRejected || got != (access.Identity{}) {
				t.Fatalf("unexpected %v, err %v", got, err)
			}
		})
	}
	for code, want := range map[string]error{"": access.ErrRejected, "failure": access.ErrUnavailable, "redirect": access.ErrUnavailable, "expired": access.ErrRejected} {
		if _, err := p.Exchange(context.Background(), code, "verifier", "nonce"); err != want {
			t.Errorf("code %q: got %v", code, err)
		}
	}
}

func sign(t *testing.T, claims map[string]any, key jose.SigningKey) string {
	t.Helper()
	signer, err := jose.NewSigner(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Sign(data)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := token.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSigningKeyOutage(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	raw := sign(t, map[string]any{"iss": issuer, "aud": "employee", "sub": "User-A", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(), "acr": "mfa", "nonce": "nonce"}, jose.SigningKey{Algorithm: jose.RS256, Key: key})
	for _, status := range []int{0, 503} {
		rt := roundTrip(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
			case issuer + "/.well-known/openid-configuration":
				return response(t, 200, metadata()), nil
			case issuer + "/token":
				return response(t, 200, map[string]any{"access_token": "ignored", "id_token": raw}), nil
			case issuer + "/keys":
				if status == 0 {
					return nil, context.DeadlineExceeded
				}
				return response(t, status, "private"), nil
			default:
				t.Fatalf("unexpected endpoint %s", r.URL)
				return nil, nil
			}
		})
		p, err := newProvider(t.Context(), issuer, "employee", "secret", callback, rt)
		if err != nil {
			t.Fatal(err)
		}
		id, err := p.Exchange(t.Context(), "code", "verifier", "nonce")
		if id != (access.Identity{}) || err != access.ErrUnavailable {
			t.Errorf("key service status %d: %v, %v", status, id, err)
		}
	}
}
