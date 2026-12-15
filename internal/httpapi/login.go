package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

type attempt struct {
	state, nonce, verifier string
	expires                time.Time
}

func randomToken() string {
	var buf [32]byte
	rand.Read(buf[:])
	return base64.RawURLEncoding.EncodeToString(buf[:])
}

func setCookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, MaxAge: age, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

const loginCookie = "__Host-login"

// Pending attempts are short-lived, process-local and bounded. A restart
// requires restarting sign-in. Never hold the lock during provider I/O.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		fail(w, 400)
		return
	}
	now := s.now()
	a := attempt{randomToken(), randomToken(), randomToken(), now.Add(5 * time.Minute)}
	browser := randomToken()
	s.mu.Lock()
	for k, v := range s.pending {
		if !now.Before(v.expires) {
			delete(s.pending, k)
		}
	}
	if len(s.pending) >= 2048 {
		s.mu.Unlock()
		fail(w, 503)
		return
	}
	delete(s.pending, token(r, loginCookie))
	s.pending[browser] = a
	s.mu.Unlock()
	setCookie(w, loginCookie, browser, 300)
	challenge := sha256.Sum256([]byte(a.verifier))
	target := s.provider.AuthorizationURL(a.state, a.nonce, base64.RawURLEncoding.EncodeToString(challenge[:]))
	http.Redirect(w, r, target, http.StatusFound)
}

func callbackError(w http.ResponseWriter, r *http.Request, err error) {
	status := reportStatus(w, authStatus(err), err)
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		fail(w, status)
		return
	}
	message := "Your employee sign-in could not be verified."
	if status == http.StatusServiceUnavailable {
		message = "Sign-in is temporarily unavailable. Please try again later."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1"><title>SurveyOS sign-in</title><main><h1>Sign-in failed</h1><p>` + message + `</p><a href="/">Return to SurveyOS</a></main></html>`))
}

func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	browser := token(r, loginCookie)
	s.mu.Lock()
	a, found := s.pending[browser]
	delete(s.pending, browser)
	s.mu.Unlock()
	setCookie(w, loginCookie, "", -1)
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !found || !s.now().Before(a.expires) || len(q["state"]) != 1 || q.Get("state") != a.state || len(q["code"]) != 1 || q.Get("code") == "" || q.Has("error") || q.Has("return") {
		callbackError(w, r, access.ErrRejected)
		return
	}
	ctx := r.Context()
	id, err := s.provider.Exchange(ctx, q.Get("code"), a.verifier, a.nonce)
	if err != nil {
		callbackError(w, r, err)
		return
	}
	if !id.MFA {
		callbackError(w, r, access.ErrRejected)
		return
	}
	bindings, err := s.directory.Lookup(ctx, id.Issuer, id.Subject)
	if err != nil {
		callbackError(w, r, err)
		return
	}
	p, err := access.Resolve(id, bindings)
	if err != nil {
		callbackError(w, r, err)
		return
	}
	raw := randomToken()
	previous := sha256.Sum256([]byte(token(r, sessionCookie)))
	if err = s.sessions.Open(ctx, id, p, sha256.Sum256([]byte(raw)), previous, w.Header().Get("X-Request-ID")); err != nil {
		callbackError(w, r, err)
		return
	}
	setCookie(w, sessionCookie, raw, 0)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
