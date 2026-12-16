package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/documents"
	"github.com/TechSolvd/SurveyOS-go/internal/screening"
	"github.com/TechSolvd/SurveyOS-go/internal/vault"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

// Directory reads current access from local records on every request.
type Directory interface {
	Lookup(context.Context, string, string) ([]access.Binding, error)
	Current(context.Context, [32]byte) (access.Principal, error)
}

// Sessions is the transaction boundary. Open must recheck the binding and
// local access, rotate the previous digest and record audit before success.
// Revoke must invalidate the digest and record audit before success.
type Sessions interface {
	Open(ctx context.Context, id access.Identity, principal access.Principal, digest, previous [32]byte, requestID string) error
	Revoke(ctx context.Context, digest [32]byte, requestID string) error
}

type server struct {
	files     *documents.Store
	vault     *vault.Service
	transfers map[string]int
	work      Workspace
	origin    string
	provider  access.Provider
	directory Directory
	sessions  Sessions
	admin     Administration
	audit     Audit
	now       func() time.Time
	handler   http.Handler
	requests  *rate.Limiter
	callers   callerLimits
	logins    *rate.Limiter
	mu        sync.Mutex
	pending   map[string]attempt
}

// New serves the employee API and fixed same-origin login routes behind TLS.
func New(origin string, provider access.Provider, directory Directory, sessions Sessions, admin Administration, audit Audit, workspace ...Workspace) (*server, error) {
	u, err := url.Parse(origin)
	if len(workspace) > 1 || err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host || provider == nil || directory == nil || sessions == nil || admin == nil || audit == nil {
		return nil, errors.New("invalid employee API configuration")
	}
	// Match the browser's serialized origin. The configured OIDC callback
	// remains exact and is registered separately with the provider.
	for _, ch := range u.Hostname() {
		if ch > 127 {
			return nil, errors.New("configure the ASCII form of the employee host")
		}
	}
	host := strings.ToLower(u.Hostname())
	if addr, err := netip.ParseAddr(host); err == nil && addr.Is6() {
		host = "[" + addr.String() + "]"
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return nil, errors.New("invalid employee API port")
		}
		if port != 443 {
			host += ":" + strconv.FormatUint(port, 10)
		}
	}
	s := &server{
		origin: "https://" + host, provider: provider, directory: directory, sessions: sessions, admin: admin, audit: audit,
		now: time.Now, pending: make(map[string]attempt),
		requests: rate.NewLimiter(100, 200), logins: rate.NewLimiter(5, 20),
	}
	if len(workspace) == 1 {
		s.work = workspace[0]
	}
	r := chi.NewRouter()
	r.Get("/auth/login", s.login)
	r.Get("/auth/callback", s.callback)
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) { fail(w, 404) })
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) { fail(w, 405) })
	s.handler = HandlerWithOptions(s, ChiServerOptions{BaseRouter: r, ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, _ error) {
		if r.Method == http.MethodPost && (r.URL.Path == "/api/v1/logout" || r.Header.Get("X-CSRF-Token") == "") {
			fail(w, 403)
			return
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/leads/") && len(r.Header.Values("If-Match")) == 0 {
			fail(w, 428)
			return
		}
		fail(w, 400)
	}})
	return s, nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Request-ID", uuid.NewString())
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if !s.callers.allow(r, s.now()) || (r.URL.Path == "/auth/login" && !s.logins.Allow()) || !s.requests.Allow() {
		h.Set("Retry-After", "1")
		fail(w, 429)
		return
	}
	// Bound pool waits and transaction retries, leaving time for failure audit.
	fileCommand := r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/offices/") && strings.Contains(r.URL.Path, "/documents/")
	upload := fileCommand && !strings.HasSuffix(r.URL.Path, "/retire")
	timeout := 30 * time.Second
	if upload || (r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/documents/")) {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	r = r.WithContext(ctx)
	out := &responseStatus{ResponseWriter: w}
	defer s.observe(r, out)
	w = out
	put := r.Method == http.MethodPut
	command := fileCommand || r.Method == http.MethodPost && (r.URL.Path == "/api/v1/storage" ||
		(strings.HasPrefix(r.URL.Path, "/api/v1/offices/") && strings.Contains(r.URL.Path, "/commands/")) ||
		(strings.HasPrefix(r.URL.Path, "/api/v1/leads/") && strings.HasSuffix(r.URL.Path, "/conversion")))
	var limit int64 = 4096
	if command {
		limit = 65536
	}
	if upload {
		limit = screening.Limit() + (32 << 10)
	}
	if len(r.RequestURI) > 8192 || r.ContentLength > limit || (!put && !command && (r.ContentLength != 0 || len(r.TransferEncoding) > 0)) {
		fail(w, 413)
		return
	}
	origins := r.Header.Values("Origin")
	if (len(origins) > 0 || put || r.Method == http.MethodPost) && (len(origins) != 1 || origins[0] != s.origin) {
		fail(w, 403)
		return
	}
	if r.URL.Path != "/auth/callback" && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		fail(w, 403)
		return
	}
	if put || command {
		if len(r.Header.Values("X-CSRF-Token")) != 1 || r.Header.Get("X-CSRF-Token") == "" {
			fail(w, 403)
			return
		}
		if (put || fileCommand || r.URL.Path == "/api/v1/storage") && len(r.Header.Values("If-Match")) == 0 {
			fail(w, 428)
			return
		}
		r.Body = http.MaxBytesReader(out.ResponseWriter, r.Body, limit)
	}
	s.handler.ServeHTTP(w, r)
}

func respond(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// All response types have fixed JSON encodings. A disconnected client cannot be retried.
	_ = json.NewEncoder(w).Encode(data)
}

func fail(w http.ResponseWriter, status int) {
	respond(w, status, Failure{Code: strings.ToLower(strings.ReplaceAll(http.StatusText(status), " ", "_")), RequestId: w.Header().Get("X-Request-ID")})
}

func authStatus(err error) int {
	if errors.Is(err, access.ErrRejected) {
		return http.StatusUnauthorized
	}
	return http.StatusServiceUnavailable
}

const sessionCookie = "__Host-session"

func token(r *http.Request, name string) string {
	cookies := r.CookiesNamed(name)
	if len(cookies) != 1 {
		return ""
	}
	raw := cookies[0].Value
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || len(decoded) != 32 || len(raw) != 43 {
		return ""
	}
	return raw
}

func csrf(raw string) string {
	sum := sha256.Sum256([]byte("surveyos.csrf.v1:" + raw))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *server) current(w http.ResponseWriter, r *http.Request) (access.Principal, bool) {
	raw := token(r, sessionCookie)
	if raw == "" {
		fail(w, 401)
		return access.Principal{}, false
	}
	p, err := s.directory.Current(r.Context(), sha256.Sum256([]byte(raw)))
	if err != nil {
		fail(w, reportStatus(w, authStatus(err), err))
		return access.Principal{}, false
	}
	return p, true
}

func (s *server) GetMe(w http.ResponseWriter, r *http.Request) {
	p, ok := s.current(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(p.UserID)
	if err != nil {
		fail(w, 503)
		return
	}
	me := Employee{UserId: id, DisplayName: p.DisplayName, CsrfToken: csrf(token(r, sessionCookie))}
	if staff, err := uuid.Parse(p.StaffID); err == nil {
		me.StaffId = &staff
	}
	indexes := make(map[string]int)
	for _, g := range p.Grants {
		if !p.Allows(g.OfficeID, g.Permission) {
			continue
		}
		i, found := indexes[g.OfficeID]
		if !found {
			office, err := uuid.Parse(g.OfficeID)
			if err != nil {
				fail(w, 503)
				return
			}
			i = len(me.Offices)
			indexes[g.OfficeID] = i
			me.Offices = append(me.Offices, Office{Id: office, Name: g.OfficeName})
		}
		o := &me.Offices[i]
		if g.TimeZone != "" {
			o.TimeZone = &g.TimeZone
		}
		if g.Permission == "dashboard.read" {
			enabled := true
			if g.Role == "coordinator" {
				o.Coordinator = &enabled
			}
			if g.Role == "employee" {
				o.Employee = &enabled
			}
		}
		if !slices.Contains(o.Permissions, g.Permission) {
			o.Permissions = append(o.Permissions, g.Permission)
		}
	}
	if len(me.Offices) == 0 {
		fail(w, 401)
		return
	}
	if s.vault != nil && s.vault.Admin(r.Context(), sessionHash(r)) {
		enabled := true
		me.StorageAdmin = &enabled
	}
	respond(w, 200, me)
}

func (s *server) Logout(w http.ResponseWriter, r *http.Request, params LogoutParams) {
	raw := token(r, sessionCookie)
	if raw == "" {
		fail(w, 401)
		return
	}
	if subtle.ConstantTimeCompare([]byte(params.XCSRFToken), []byte(csrf(raw))) != 1 {
		fail(w, 403)
		return
	}
	if err := s.sessions.Revoke(r.Context(), sha256.Sum256([]byte(raw)), w.Header().Get("X-Request-ID")); err != nil {
		fail(w, reportStatus(w, authStatus(err), err))
		return
	}
	setCookie(w, sessionCookie, "", -1)
	w.WriteHeader(204)
}
