package authtest_test

import (
	"net/url"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/authtest"
)

func TestFixedLogin(t *testing.T) {
	identity := access.Identity{Issuer: "https://login.example.invalid", Subject: "employee"}
	var p access.Provider = authtest.Provider{Code: "fixture", Identity: identity}
	target, err := url.Parse(p.AuthorizationURL("state", "nonce", "challenge"))
	if err != nil || target.Host != "login.example.invalid" || target.Query().Get("state") != "state" ||
		target.Query().Get("nonce") != "nonce" || target.Query().Get("code_challenge") != "challenge" {
		t.Fatalf("unexpected redirect: %v (%v)", target, err)
	}
	got, err := p.Exchange(t.Context(), "fixture", "verifier", "nonce")
	if err != nil || got != identity {
		t.Fatalf("expected configured identity including absent MFA: %v, %v", got, err)
	}
	for _, args := range [][3]string{{"other", "verifier", "nonce"}, {"fixture", "", "nonce"}, {"fixture", "verifier", ""}} {
		if _, err := p.Exchange(t.Context(), args[0], args[1], args[2]); err != access.ErrRejected {
			t.Fatalf("invalid credentials returned %v", err)
		}
	}
}
