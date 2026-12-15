package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/authtest"
)

const origin = "https://office.example.invalid"
const office = "55555555-5555-4555-8555-555555555555"

type fixture struct {
	access.Binding
	sessions map[[32]byte]bool
}

func (f *fixture) Lookup(context.Context, string, string) ([]access.Binding, error) {
	return []access.Binding{f.Binding}, nil
}
func (f *fixture) Current(_ context.Context, k [32]byte) (access.Principal, error) {
	if !f.sessions[k] || f.Disabled {
		return access.Principal{}, access.ErrRejected
	}
	return f.Principal, nil
}
func (f *fixture) Open(_ context.Context, _ access.Identity, _ access.Principal, k, old [32]byte, _ string) error {
	delete(f.sessions, old)
	f.sessions[k] = true
	return nil
}
func (f *fixture) Revoke(_ context.Context, k [32]byte, _ string) error {
	delete(f.sessions, k)
	return nil
}

func setup(t *testing.T, mfa bool) (*server, *fixture) {
	t.Helper()
	f := &fixture{Binding: access.Binding{Issuer: "https://example.invalid", Subject: "alice", Principal: access.Principal{
		UserID: "11111111-1111-4111-8111-111111111111", StaffID: "staff", DisplayName: "Alice Test",
		Grants: []access.Grant{{OfficeID: office, OfficeName: "North", Role: "employee", Permission: "dashboard.read"}},
	}}, sessions: make(map[[32]byte]bool)}
	provider := authtest.Provider{Code: "ok", Identity: access.Identity{Issuer: f.Issuer, Subject: f.Subject, MFA: mfa}}
	s, err := New(origin, provider, f, f)
	if err != nil {
		t.Fatal(err)
	}
	return s, f
}
func request(t *testing.T, h http.Handler, path string, c *http.Cookie, from, csrf string, want int) *http.Response {
	t.Helper()
	method := http.MethodGet
	if path == "/api/v1/logout" {
		method = http.MethodPost
	}
	r := httptest.NewRequest(method, origin+path, nil)
	if c != nil {
		r.AddCookie(c)
	}
	if from != "" {
		r.Header.Set("Origin", from)
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Request-ID") == "" {
		t.Fatalf("%s got %d %v %s, want %d", path, w.Code, w.Header(), w.Body.String(), want)
	}
	return w.Result()
}
func cookie(t *testing.T, r *http.Response, name string) *http.Cookie {
	t.Helper()
	for _, c := range r.Cookies() {
		if c.Name == name && c.HttpOnly && c.Secure && c.SameSite == http.SameSiteLaxMode && c.Path == "/" && c.Domain == "" {
			return c
		}
	}
	t.Fatalf("missing secure %s", name)
	return nil
}
func begin(t *testing.T, h http.Handler) (string, *http.Cookie) {
	t.Helper()
	res := request(t, h, "/auth/login", nil, "", "", 302)
	location, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := location.Query()
	if q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		t.Fatal("incomplete authorization request")
	}
	return "/auth/callback?code=ok&state=" + q.Get("state"), cookie(t, res, "__Host-login")
}
func TestEmployeeLifecycle(t *testing.T) {
	s, f := setup(t, true)
	path, browser := begin(t, s)
	res := request(t, s, path, browser, "", "", 303)
	c := cookie(t, res, "__Host-session")
	if !f.sessions[sha256.Sum256([]byte(c.Value))] || len(f.sessions) != 1 {
		t.Fatal("session digest not stored")
	}
	request(t, s, path, browser, "", "", 401)
	var employee Employee
	if err := json.NewDecoder(request(t, s, "/api/v1/me", c, "", "", 200).Body).Decode(&employee); err != nil {
		t.Fatal(err)
	}
	if employee.CsrfToken == "" || employee.DisplayName != "Alice Test" || len(employee.Offices) != 1 || employee.Offices[0].Name != "North" {
		t.Fatal("bad projection")
	}
	path = "/api/v1/dashboard?officeId=" + office
	var home Dashboard
	if err := json.NewDecoder(request(t, s, path, c, "", "", 200).Body).Decode(&home); err != nil || home.Rows == nil || len(home.Rows) != 0 || home.Total != 0 || home.AsOf.IsZero() {
		t.Fatalf("bad home %v %v", home, err)
	}
	request(t, s, path+"&officeId="+office, c, "", "", 400)
	request(t, s, "/api/v1/dashboard?officeId="+strings.Replace(office, "5", "3", 1), c, "", "", 403)
	request(t, s, path, c, "https://other.invalid", "", 403)
	f.Principal.Grants = nil
	request(t, s, path, c, "", "", 403)
	f.Disabled = true
	request(t, s, "/api/v1/me", c, "", "", 401)
	f.Disabled = false
	request(t, s, "/api/v1/logout", c, origin, "", 403)
	request(t, s, "/api/v1/logout", c, origin, "bad", 403)
	request(t, s, "/api/v1/logout", c, "", employee.CsrfToken, 403)
	request(t, s, "/api/v1/logout", c, origin, employee.CsrfToken, 204)
	request(t, s, "/api/v1/me", c, "", "", 401)
}
func TestRejectLogin(t *testing.T) {
	s, f := setup(t, true)
	request(t, s, "/auth/login?return=https://example.invalid", nil, "", "", 400)
	path, c := begin(t, s)
	request(t, s, path, nil, "", "", 401)
	request(t, s, path+"&code=again", c, "", "", 401)
	path, c = begin(t, s)
	s.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	request(t, s, path, c, "", "", 401)
	if len(f.sessions) != 0 {
		t.Fatal("invalid login issued a session")
	}
	for _, mfa := range []bool{false, true} {
		h, store := setup(t, mfa)
		if mfa {
			store.Subject = "someone-else"
		}
		path, c = begin(t, h)
		request(t, h, path, c, "", "", 401)
		if len(store.sessions) != 0 {
			t.Fatal("invalid principal")
		}
	}
}
