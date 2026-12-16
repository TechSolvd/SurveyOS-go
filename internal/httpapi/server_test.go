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
	"github.com/TechSolvd/SurveyOS-go/internal/work"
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
	s, err := New(origin, provider, f, f, f, f, testWorkspace{})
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
	request(t, s, "/api/v1/logout", c, "null", employee.CsrfToken, 403)
	request(t, s, "/api/v1/logout", c, "https://other.invalid", employee.CsrfToken, 403)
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

type unavailableSessions struct{}

func (unavailableSessions) Open(context.Context, access.Identity, access.Principal, [32]byte, [32]byte, string) error {
	return access.ErrUnavailable
}

func (unavailableSessions) Revoke(context.Context, [32]byte, string) error {
	return access.ErrUnavailable
}

func TestLoginRequiresSessionCommit(t *testing.T) {
	h, _ := setup(t, true)
	h.sessions = unavailableSessions{}
	path, browser := begin(t, h)
	res := request(t, h, path, browser, "", "", 503)
	for _, c := range res.Cookies() {
		if c.Name == sessionCookie {
			t.Fatal("session cookie issued before commit")
		}
	}
	request(t, h, path, browser, "", "", 401)
}

func TestStateAndRequestBoundaries(t *testing.T) {
	h, _ := setup(t, true)
	path, first := begin(t, h)
	_, other := begin(t, h)
	request(t, h, path, other, "", "", 401)
	request(t, h, path, first, "", "", 303)
	request(t, h, "/api/v1/me", nil, "", "", 401)
	request(t, h, "/portal", nil, "", "", 404)
	request(t, h, "/auth/login?"+strings.Repeat("a", 8193), nil, "", "", 413)
	h.requests.SetBurst(0)
	r := request(t, h, "/auth/login", nil, "", "", 429)
	if r.Header.Get("Retry-After") == "" {
		t.Fatal("missing retry guidance")
	}
}

func TestBrowserCallbackError(t *testing.T) {
	h, _ := setup(t, true)
	r := httptest.NewRequest("GET", origin+"/auth/callback?error_description=private", nil)
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 || !strings.Contains(w.Body.String(), `href="/"`) || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("unsafe or unusable callback: %d %s", w.Code, w.Body.String())
	}
}

func (*fixture) Members(context.Context, [32]byte, string) ([]access.Member, error) {
	return nil, access.ErrForbidden
}
func (*fixture) Events(context.Context, [32]byte, string) ([]access.Event, error) {
	return nil, access.ErrForbidden
}
func (*fixture) ChangeRoles(context.Context, [32]byte, access.ChangeRoles) (int64, error) {
	return 0, access.ErrForbidden
}
func (*fixture) Failure(context.Context, access.Failure) error { return nil }

func TestRoleBodyLimits(t *testing.T) {
	h, f := setup(t, true)
	f.Principal.Grants = []access.Grant{{OfficeID: office, Role: "administrator", Permission: "grants.manage"}}
	raw := randomToken()
	f.sessions[sha256.Sum256([]byte(raw))] = true
	for _, tc := range []struct {
		media, body string
		want        int
	}{
		{"text/plain", `{"roles":[]}`, 415},
		{"application/json", `{"roles":[]}` + strings.Repeat(" ", 4096), 413},
		{"application/json", `{"roles":[],"\u0072oles":["employee"]}`, 400},
		{"application/json", `{"roles":[]}`, 403}, // Valid input reaches the rejecting fixture.
	} {
		r := httptest.NewRequest("PUT", origin+"/api/v1/offices/"+office+"/members/"+office+"/roles", strings.NewReader(tc.body))
		r.ContentLength = -1
		r.TransferEncoding = []string{"chunked"}
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: raw})
		r.Header.Set("Origin", origin)
		r.Header.Set("If-Match", `"1"`)
		r.Header.Set("Idempotency-Key", office)
		r.Header.Set("X-CSRF-Token", csrf(raw))
		r.Header.Set("Content-Type", tc.media)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %d bytes: got %d want %d", tc.media, len(tc.body), w.Code, tc.want)
		}
	}
}

func TestRequestDeadline(t *testing.T) {
	h, _ := setup(t, true)
	h.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 30*time.Second {
			t.Error("request needs a bounded deadline")
		}
		w.WriteHeader(204)
	})
	request(t, h, "/api/v1/me", nil, "", "", 204)
}

func TestBrowserOrigin(t *testing.T) {
	base, f := setup(t, true)
	for _, tc := range []struct {
		configured, sent string
		status           int
	}{
		{origin + ":443", origin, 204},
		{"https://OFFICE.example.invalid", origin, 204},
		{origin + ":8443", origin, 403},
		{origin + ":8443", origin + ":8443", 204},
		{origin, origin + ":8443", 403},
	} {
		h, err := New(tc.configured, base.provider, f, f, f, f)
		if err != nil {
			t.Fatal(err)
		}
		raw := randomToken()
		f.sessions[sha256.Sum256([]byte(raw))] = true
		request(t, h, "/api/v1/logout", &http.Cookie{Name: sessionCookie, Value: raw}, tc.sent, csrf(raw), tc.status)
	}
}

type sqlFailure string

func (e sqlFailure) Error() string    { return "private upstream detail" }
func (e sqlFailure) SQLState() string { return string(e) }

func TestSafeFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{sqlFailure("55P03"), "lock_unavailable"},
		{sqlFailure("42501"), "database_permissions"},
		{sqlFailure("secret"), "database"},
		{context.DeadlineExceeded, "deadline"},
		{access.ErrUnavailable, "provider"},
	} {
		if got := failureClass(tc.err); got != tc.want {
			t.Fatalf("unexpected failure class %q", got)
		}
	}
}

type testWorkspace struct{ Workspace }

func (testWorkspace) Dashboard(_ context.Context, _ [32]byte, f work.Filter) (work.Dashboard, error) {
	return work.Dashboard{AsOf: time.Now().UTC(), OfficeID: f.OfficeID, Rows: []work.Job{}, Recent: []work.Job{}}, nil
}
