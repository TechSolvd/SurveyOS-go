#!/usr/bin/env bash

# Acceptance tests for the role replacement endpoint (E1, ADR 0004, A3):
#
#   PUT /api/v1/offices/{officeId}/members/{staffId}/roles
#
# The suite is an offline HTTP contract test. It copies go.mod, go.sum and
# internal/ into a temporary module, drops every existing *_test.go file from
# the copied httpapi package (so no unit test helper is reused), writes an
# independent Go test into that package and runs it with GOPROXY=off. It uses
# only in-memory stubs plus authtest.Provider: no live provider, no database.
#
# The contract under test:
#   New(origin, provider, directory, sessions, admin, audit) (*server, error)
#   Administration.ChangeRoles(ctx, sessionDigest, access.ChangeRoles) (int64, error)
#   access.ErrForbidden 403, ErrConflict 409, ErrStale 412, ErrInvalid 422,
#   ErrNotFound 404, ErrRejected 401.
#
# Before the implementation exists this suite is expected to fail (the copied
# package does not compile against the new New signature and access types).

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Top-level Go tests that must run and pass. Guards against a run in which the
# -run filter silently matches nothing.
expected_tests=8

if ! command -v go >/dev/null 2>&1; then
    printf 'FAIL: go toolchain not found on PATH\n' >&2
    exit 1
fi

module="$work/module"
mkdir -p "$module"
cp -Rp "$root/go.mod" "$root/go.sum" "$root/internal" "$module/"

# Independence: remove every pre-existing test file from the copied package.
find "$module/internal/httpapi" -maxdepth 1 -name '*_test.go' -delete

cat >"$module/internal/httpapi/membership_contract_test.go" <<'GO'
package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/authtest"
)

const (
	mcOrigin      = "https://office.example.invalid"
	mcOffice      = "55555555-5555-4555-8555-555555555555"
	mcOtherOffice = "66666666-6666-4666-8666-666666666666"
	mcUser        = "11111111-1111-4111-8111-111111111111"
	mcActor       = "22222222-2222-4222-8222-222222222222"
	mcTarget      = "33333333-3333-4333-8333-333333333333"
	mcOtherStaff  = "88888888-8888-4888-8888-888888888888"
	mcKey         = "44444444-4444-4444-8444-444444444444"
	mcKey2        = "77777777-7777-4777-8777-777777777777"
	mcLeak        = "pq: password authentication failed for user secret-detail"
)

var mcRoles = []string{"employee", "coordinator", "administrator", "auditor", "billing"}

// mcStore is both Directory and Sessions.
type mcStore struct {
	mu       sync.Mutex
	binding  access.Binding
	sessions map[[32]byte]bool
}

func (s *mcStore) Lookup(context.Context, string, string) ([]access.Binding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []access.Binding{s.binding}, nil
}

func (s *mcStore) Current(_ context.Context, k [32]byte) (access.Principal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sessions[k] {
		return access.Principal{}, access.ErrRejected
	}
	return s.binding.Principal, nil
}

func (s *mcStore) Open(_ context.Context, _ access.Identity, _ access.Principal, k, old [32]byte, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, old)
	s.sessions[k] = true
	return nil
}

func (s *mcStore) Revoke(_ context.Context, k [32]byte, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, k)
	return nil
}

func (s *mcStore) revokeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.sessions)
}

func (s *mcStore) setGrants(g ...access.Grant) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binding.Principal.Grants = g
}

type mcReceipt struct {
	office, staff string
	version       int64
	roles         []string
	result        int64
}

// mcAdmin models the documented semantics of the transactional boundary:
// reauthorize per attempt, receipts scoped to acting staff and key, replay
// returns the original version, changed input conflicts, stale versions are
// refused. It counts calls separately from committed mutations.
type mcAdmin struct {
	store     *mcStore
	mu        sync.Mutex
	version   int64
	err       error
	calls     []access.ChangeRoles
	digests   [][32]byte
	mutations int
	receipts  map[string]mcReceipt
}

func (a *mcAdmin) Members(context.Context, [32]byte, string) ([]access.Member, error) {
	return nil, nil
}

func (a *mcAdmin) Events(context.Context, [32]byte, string) ([]access.Event, error) {
	return nil, nil
}

func (a *mcAdmin) ChangeRoles(ctx context.Context, digest [32]byte, cmd access.ChangeRoles) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cmd.Roles = slices.Clone(cmd.Roles)
	a.calls = append(a.calls, cmd)
	a.digests = append(a.digests, digest)
	if a.err != nil {
		return 0, a.err
	}
	p, err := a.store.Current(ctx, digest)
	if err != nil {
		return 0, access.ErrRejected
	}
	if !p.Allows(cmd.OfficeID, "grants.manage") {
		return 0, access.ErrForbidden
	}
	roles := slices.Clone(cmd.Roles)
	slices.Sort(roles)
	for _, r := range roles {
		if !slices.Contains(mcRoles, r) {
			return 0, access.ErrInvalid
		}
	}
	rk := p.StaffID + "/" + cmd.Key
	if got, ok := a.receipts[rk]; ok {
		if got.office != cmd.OfficeID || got.staff != cmd.StaffID || got.version != cmd.Version || !slices.Equal(got.roles, roles) {
			return 0, access.ErrConflict
		}
		return got.result, nil
	}
	if cmd.Version != a.version {
		return 0, access.ErrStale
	}
	a.version++
	a.mutations++
	a.receipts[rk] = mcReceipt{office: cmd.OfficeID, staff: cmd.StaffID, version: cmd.Version, roles: roles, result: a.version}
	return a.version, nil
}

func (a *mcAdmin) recorded() ([]access.ChangeRoles, [][32]byte, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.calls), slices.Clone(a.digests), a.mutations
}

type mcAudit struct {
	mu sync.Mutex
	n  int
}

func (a *mcAudit) Failure(context.Context, access.Failure) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.n++
	return nil
}

type mcEnv struct {
	t       *testing.T
	srv     *server
	store   *mcStore
	admin   *mcAdmin
	audit   *mcAudit
	session *http.Cookie
	csrf    string
}

func mcSetup(t *testing.T) *mcEnv {
	t.Helper()
	store := &mcStore{sessions: make(map[[32]byte]bool)}
	store.binding = access.Binding{
		Issuer: "https://example.invalid", Subject: "admin-subject",
		Principal: access.Principal{
			UserID: mcUser, StaffID: mcActor, DisplayName: "Admin Test",
			Grants: []access.Grant{{OfficeID: mcOffice, OfficeName: "North", Role: "administrator", Permission: "grants.manage"}},
		},
	}
	admin := &mcAdmin{store: store, version: 3, receipts: make(map[string]mcReceipt)}
	audit := &mcAudit{}
	provider := authtest.Provider{Code: "ok", Identity: access.Identity{Issuer: store.binding.Issuer, Subject: store.binding.Subject, MFA: true}}
	srv, err := New(mcOrigin, provider, store, store, admin, audit)
	if err != nil {
		t.Fatal(err)
	}
	e := &mcEnv{t: t, srv: srv, store: store, admin: admin, audit: audit}
	e.login()
	return e
}

func (e *mcEnv) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	return w
}

// login uses the test adapter challenge cookie and callback, then reads the
// CSRF token from /api/v1/me.
func (e *mcEnv) login() {
	e.t.Helper()
	w := e.serve(httptest.NewRequest(http.MethodGet, mcOrigin+"/auth/login", nil))
	if w.Code != http.StatusFound {
		e.t.Fatalf("login start: status %d: %s", w.Code, w.Body.String())
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Query().Get("state") == "" {
		e.t.Fatalf("login start: bad redirect %q", w.Header().Get("Location"))
	}
	var browser *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-login" {
			browser = c
		}
	}
	if browser == nil {
		e.t.Fatal("login start: missing challenge cookie")
	}
	r := httptest.NewRequest(http.MethodGet, mcOrigin+"/auth/callback?code=ok&state="+url.QueryEscape(loc.Query().Get("state")), nil)
	r.AddCookie(browser)
	w = e.serve(r)
	if w.Code != http.StatusSeeOther {
		e.t.Fatalf("callback: status %d: %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-session" && c.Value != "" {
			e.session = c
		}
	}
	if e.session == nil {
		e.t.Fatal("callback: missing session cookie")
	}
	r = httptest.NewRequest(http.MethodGet, mcOrigin+"/api/v1/me", nil)
	r.AddCookie(e.session)
	w = e.serve(r)
	if w.Code != http.StatusOK {
		e.t.Fatalf("me: status %d: %s", w.Code, w.Body.String())
	}
	var me struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil || me.CSRFToken == "" {
		e.t.Fatalf("me: no CSRF token: %v", err)
	}
	e.csrf = me.CSRFToken
}

type mcCall struct {
	office, staff string
	header        http.Header
	body          string
	session       *http.Cookie
}

// valid returns a fully valid command: recognized administrator, exact
// origin, session CSRF, UUID v4 key, strong quoted numeric version, JSON.
func (e *mcEnv) valid() *mcCall {
	h := http.Header{}
	h.Set("Origin", mcOrigin)
	h.Set("X-CSRF-Token", e.csrf)
	h.Set("If-Match", `"3"`)
	h.Set("Idempotency-Key", mcKey)
	h.Set("Content-Type", "application/json")
	return &mcCall{office: mcOffice, staff: mcTarget, header: h, body: `{"roles":["coordinator"]}`, session: e.session}
}

func (e *mcEnv) send(c *mcCall) *httptest.ResponseRecorder {
	target := mcOrigin + "/api/v1/offices/" + c.office + "/members/" + c.staff + "/roles"
	r := httptest.NewRequest(http.MethodPut, target, strings.NewReader(c.body))
	for k, v := range c.header {
		r.Header[k] = slices.Clone(v)
	}
	if c.session != nil {
		r.AddCookie(c.session)
	}
	return e.serve(r)
}

func mcFailure(t *testing.T, w *httptest.ResponseRecorder, want ...int) {
	t.Helper()
	if !slices.Contains(want, w.Code) {
		t.Fatalf("status %d, want one of %v: %s", w.Code, want, w.Body.String())
	}
	id := w.Header().Get("X-Request-ID")
	if id == "" || w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("bad failure headers: %v", w.Header())
	}
	var f struct {
		Code      string `json:"code"`
		RequestID string `json:"requestId"`
	}
	dec := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil || f.Code == "" || f.RequestID != id {
		t.Fatalf("bad failure body %q: %v", w.Body.String(), err)
	}
	if strings.Contains(w.Body.String(), "secret-detail") {
		t.Fatalf("failure leaks internal detail: %s", w.Body.String())
	}
}

func mcVersion(t *testing.T, w *httptest.ResponseRecorder) int64 {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", w.Code, w.Body.String())
	}
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Request-ID") == "" {
		t.Fatalf("bad success headers: %v", w.Header())
	}
	var body struct {
		Version int64 `json:"version"`
	}
	dec := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Version < 1 {
		t.Fatalf("bad success body %q: %v", w.Body.String(), err)
	}
	return body.Version
}

func (e *mcEnv) wantNoCalls() {
	e.t.Helper()
	calls, _, mutations := e.admin.recorded()
	if len(calls) != 0 || mutations != 0 {
		e.t.Fatalf("invalid request reached the domain: %d calls, %d mutations", len(calls), mutations)
	}
}

func (e *mcEnv) wantNoMutations() {
	e.t.Helper()
	if _, _, mutations := e.admin.recorded(); mutations != 0 {
		e.t.Fatalf("%d mutations, want 0", mutations)
	}
}

func TestMembershipContractSuccess(t *testing.T) {
	e := mcSetup(t)
	c := e.valid()
	c.body = `{"roles":["employee","coordinator"]}`
	w := e.send(c)
	if v := mcVersion(t, w); v != 4 {
		t.Fatalf("version %d, want 4", v)
	}
	calls, digests, mutations := e.admin.recorded()
	if len(calls) != 1 || mutations != 1 {
		t.Fatalf("%d calls, %d mutations, want 1 and 1", len(calls), mutations)
	}
	got := calls[0]
	roles := slices.Clone(got.Roles)
	slices.Sort(roles)
	if got.OfficeID != mcOffice || got.StaffID != mcTarget || got.Key != mcKey || got.Version != 3 ||
		got.RequestID == "" || got.RequestID != w.Header().Get("X-Request-ID") ||
		!slices.Equal(roles, []string{"coordinator", "employee"}) {
		t.Fatalf("command not forwarded faithfully: %+v", got)
	}
	if digests[0] != sha256.Sum256([]byte(e.session.Value)) {
		t.Fatal("administration did not receive the session digest")
	}
	e.audit.mu.Lock()
	defer e.audit.mu.Unlock()
	if e.audit.n != 0 {
		t.Fatalf("success reported %d failure audits", e.audit.n)
	}
}

func TestMembershipContractValidBoundaries(t *testing.T) {
	t.Run("empty roles end membership", func(t *testing.T) {
		e := mcSetup(t)
		c := e.valid()
		c.body = `{"roles":[]}`
		mcVersion(t, e.send(c))
		calls, _, mutations := e.admin.recorded()
		if len(calls) != 1 || len(calls[0].Roles) != 0 || mutations != 1 {
			t.Fatalf("empty role list not forwarded: %+v %d", calls, mutations)
		}
	})
	t.Run("largest int64 version", func(t *testing.T) {
		e := mcSetup(t)
		e.admin.version = math.MaxInt64 - 1
		c := e.valid()
		c.header.Set("If-Match", fmt.Sprintf(`"%d"`, int64(math.MaxInt64-1)))
		if v := mcVersion(t, e.send(c)); v != math.MaxInt64 {
			t.Fatalf("version %d", v)
		}
		calls, _, _ := e.admin.recorded()
		if len(calls) != 1 || calls[0].Version != math.MaxInt64-1 {
			t.Fatalf("version not forwarded exactly: %+v", calls)
		}
	})
	t.Run("version one", func(t *testing.T) {
		e := mcSetup(t)
		e.admin.version = 1
		c := e.valid()
		c.header.Set("If-Match", `"1"`)
		if v := mcVersion(t, e.send(c)); v != 2 {
			t.Fatalf("version %d", v)
		}
	})
}

func TestMembershipContractSecurityPreconditions(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*mcEnv, *mcCall)
		want   []int
	}{
		{"missing origin", func(_ *mcEnv, c *mcCall) { c.header.Del("Origin") }, []int{403}},
		{"foreign origin", func(_ *mcEnv, c *mcCall) { c.header.Set("Origin", "https://other.invalid") }, []int{403}},
		{"origin with trailing slash", func(_ *mcEnv, c *mcCall) { c.header.Set("Origin", mcOrigin+"/") }, []int{403}},
		{"duplicate origin", func(_ *mcEnv, c *mcCall) { c.header["Origin"] = []string{mcOrigin, mcOrigin} }, []int{403}},
		{"cross-site fetch", func(_ *mcEnv, c *mcCall) { c.header.Set("Sec-Fetch-Site", "cross-site") }, []int{403}},
		{"missing csrf", func(_ *mcEnv, c *mcCall) { c.header.Del("X-CSRF-Token") }, []int{403}},
		{"empty csrf", func(_ *mcEnv, c *mcCall) { c.header.Set("X-CSRF-Token", "") }, []int{403}},
		{"wrong csrf", func(_ *mcEnv, c *mcCall) { c.header.Set("X-CSRF-Token", "wrong") }, []int{403}},
		{"missing session", func(_ *mcEnv, c *mcCall) { c.session = nil }, []int{401}},
		{"unknown session", func(_ *mcEnv, c *mcCall) {
			c.session = &http.Cookie{Name: "__Host-session", Value: strings.Repeat("A", 43)}
		}, []int{401, 403}},
		{"revoked session", func(e *mcEnv, _ *mcCall) { e.store.revokeAll() }, []int{401}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := mcSetup(t)
			c := e.valid()
			tc.mutate(e, c)
			mcFailure(t, e.send(c), tc.want...)
			e.wantNoCalls()
		})
	}
}

func TestMembershipContractAuthorization(t *testing.T) {
	cases := []struct {
		name   string
		grants []access.Grant
	}{
		{"employee only", []access.Grant{{OfficeID: mcOffice, OfficeName: "North", Role: "employee", Permission: "dashboard.read"}}},
		{"auditor only", []access.Grant{{OfficeID: mcOffice, OfficeName: "North", Role: "auditor", Permission: "audit.read"}}},
		{"administrator of another office", []access.Grant{{OfficeID: mcOtherOffice, OfficeName: "South", Role: "administrator", Permission: "grants.manage"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := mcSetup(t)
			e.store.setGrants(tc.grants...)
			mcFailure(t, e.send(e.valid()), 403)
			e.wantNoMutations()
		})
	}
}

func TestMembershipContractRequestValidation(t *testing.T) {
	type tc struct {
		name   string
		mutate func(*mcCall)
		want   []int
	}
	cases := []tc{
		{"missing if-match", func(c *mcCall) { c.header.Del("If-Match") }, []int{428}},
		{"present empty if-match header", func(c *mcCall) { c.header["If-Match"] = []string{""} }, []int{400}},
		{"two if-match headers", func(c *mcCall) { c.header["If-Match"] = []string{`"3"`, `"3"`} }, []int{400}},
		{"missing idempotency key", func(c *mcCall) { c.header.Del("Idempotency-Key") }, []int{400, 428}},
		{"idempotency key not a uuid", func(c *mcCall) { c.header.Set("Idempotency-Key", "not-a-key") }, []int{400}},
		{"two idempotency keys", func(c *mcCall) { c.header["Idempotency-Key"] = []string{mcKey, mcKey2} }, []int{400}},
		{"office id not a uuid", func(c *mcCall) { c.office = "not-a-uuid" }, []int{400}},
		{"staff id not a uuid", func(c *mcCall) { c.staff = "not-a-uuid" }, []int{400}},
		{"duplicate role in list", func(c *mcCall) { c.body = `{"roles":["employee","employee"]}` }, []int{400, 422}},
	}
	for _, v := range []string{
		`3`, `W/"3"`, `"0"`, `"03"`, `"-1"`, `"abc"`, `""`, `*`, `"9223372036854775808"`,
	} {
		cases = append(cases, tc{"malformed if-match " + v, func(c *mcCall) { c.header.Set("If-Match", v) }, []int{400}})
	}
	for name, body := range map[string]string{
		"empty body":              ``,
		"truncated json":          `{`,
		"not json":                `roles`,
		"null":                    `null`,
		"array":                   `[]`,
		"string":                  `"roles"`,
		"missing roles":           `{}`,
		"null roles":              `{"roles":null}`,
		"roles is a string":       `{"roles":"employee"}`,
		"roles is an object":      `{"roles":{}}`,
		"role is a number":        `{"roles":[1]}`,
		"role is null":            `{"roles":[null]}`,
		"unknown key":             `{"roles":["employee"],"extra":true}`,
		"only unknown key":        `{"version":4}`,
		"wrong key case":          `{"Roles":["employee"]}`,
		"duplicate key":           `{"roles":["employee"],"roles":["auditor"]}`,
		"duplicate key same":      `{"roles":["employee"],"roles":["employee"]}`,
		"duplicate escaped key":   "{\"\x5cu0072oles\":[\"employee\"],\"roles\":[\"auditor\"]}",
		"trailing document":       `{"roles":["employee"]}{"roles":[]}`,
		"trailing garbage":        `{"roles":["employee"]} x`,
		"unterminated role array": `{"roles":["employee"}`,
	} {
		cases = append(cases, tc{"body " + name, func(c *mcCall) { c.body = body }, []int{400}})
	}
	for _, x := range cases {
		t.Run(x.name, func(t *testing.T) {
			e := mcSetup(t)
			c := e.valid()
			x.mutate(c)
			mcFailure(t, e.send(c), x.want...)
			e.wantNoCalls()
		})
	}
}

func TestMembershipContractErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want []int
	}{
		{"forbidden", access.ErrForbidden, []int{403}},
		{"conflict", access.ErrConflict, []int{409}},
		{"stale", access.ErrStale, []int{412}},
		{"invalid", access.ErrInvalid, []int{422}},
		{"not found", access.ErrNotFound, []int{404}},
		{"rejected", access.ErrRejected, []int{401}},
		{"wrapped forbidden", fmt.Errorf("authorize: %w", access.ErrForbidden), []int{403}},
		{"wrapped conflict", fmt.Errorf("receipt: %w", access.ErrConflict), []int{409}},
		{"wrapped stale", fmt.Errorf("%s: %w", mcLeak, access.ErrStale), []int{412}},
		{"wrapped invalid", fmt.Errorf("roles: %w", access.ErrInvalid), []int{422}},
		{"wrapped not found", fmt.Errorf("staff: %w", access.ErrNotFound), []int{404}},
		{"wrapped rejected", fmt.Errorf("session: %w", access.ErrRejected), []int{401}},
		{"unavailable", access.ErrUnavailable, []int{503}},
		{"unclassified failure", errors.New(mcLeak), []int{500, 503}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := mcSetup(t)
			e.admin.err = tc.err
			mcFailure(t, e.send(e.valid()), tc.want...)
			calls, _, mutations := e.admin.recorded()
			if len(calls) != 1 || mutations != 0 {
				t.Fatalf("%d calls, %d mutations, want 1 and 0", len(calls), mutations)
			}
		})
	}
	t.Run("unknown role is invalid", func(t *testing.T) {
		e := mcSetup(t)
		c := e.valid()
		c.body = `{"roles":["superuser"]}`
		mcFailure(t, e.send(c), 422)
		e.wantNoMutations()
	})
}

func TestMembershipContractVersionAndReplay(t *testing.T) {
	e := mcSetup(t)
	steps := []struct {
		name      string
		mutate    func(*mcCall)
		want      int
		version   int64
		mutations int
	}{
		{"stale precondition", func(c *mcCall) { c.header.Set("If-Match", `"2"`) }, 412, 0, 0},
		{"first command", func(c *mcCall) { c.body = `{"roles":["coordinator","employee"]}` }, 200, 4, 1},
		{"lost response retry with reordered roles", func(c *mcCall) { c.body = `{"roles":["employee","coordinator"]}` }, 200, 4, 1},
		{"same key with different roles", func(c *mcCall) { c.body = `{"roles":["auditor"]}` }, 409, 0, 1},
		{"same key with different target", func(c *mcCall) { c.staff = mcOtherStaff; c.body = `{"roles":["employee","coordinator"]}` }, 409, 0, 1},
		{"new key with stale version", func(c *mcCall) { c.header.Set("Idempotency-Key", mcKey2) }, 412, 0, 1},
		{"new key with current version", func(c *mcCall) {
			c.header.Set("Idempotency-Key", mcKey2)
			c.header.Set("If-Match", `"4"`)
			c.body = `{"roles":["billing"]}`
		}, 200, 5, 2},
		{"replay after a later change", func(c *mcCall) { c.body = `{"roles":["coordinator","employee"]}` }, 200, 4, 2},
	}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			c := e.valid()
			s.mutate(c)
			w := e.send(c)
			if s.want == http.StatusOK {
				if v := mcVersion(t, w); v != s.version {
					t.Fatalf("version %d, want %d", v, s.version)
				}
			} else {
				mcFailure(t, w, s.want)
			}
			if _, _, m := e.admin.recorded(); m != s.mutations {
				t.Fatalf("%d mutations, want %d", m, s.mutations)
			}
		})
	}
}

func TestMembershipContractConcurrentCommands(t *testing.T) {
	const n = 16
	run := func(e *mcEnv, key func(int) string) []*httptest.ResponseRecorder {
		out := make([]*httptest.ResponseRecorder, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c := e.valid()
				c.header.Set("Idempotency-Key", key(i))
				out[i] = e.send(c)
			}()
		}
		wg.Wait()
		return out
	}
	t.Run("one key", func(t *testing.T) {
		e := mcSetup(t)
		for _, w := range run(e, func(int) string { return mcKey }) {
			if v := mcVersion(t, w); v != 4 {
				t.Fatalf("version %d, want the original 4", v)
			}
		}
		if _, _, m := e.admin.recorded(); m != 1 {
			t.Fatalf("%d mutations, want 1", m)
		}
	})
	t.Run("distinct keys on one version", func(t *testing.T) {
		e := mcSetup(t)
		won := 0
		for _, w := range run(e, func(i int) string { return fmt.Sprintf("44444444-4444-4444-8444-%012d", i) }) {
			if w.Code == http.StatusOK {
				won++
				if v := mcVersion(t, w); v != 4 {
					t.Fatalf("version %d, want 4", v)
				}
				continue
			}
			mcFailure(t, w, 412)
		}
		if _, _, m := e.admin.recorded(); won != 1 || m != 1 {
			t.Fatalf("%d winners, %d mutations, want 1 and 1", won, m)
		}
	})
}
GO

status=0
output="$(
    GOPROXY=off GOFLAGS=-mod=readonly GOWORK=off \
        go -C "$module" test -count=1 -v ./internal/httpapi -run '^TestMembershipContract' 2>&1
)" || status=$?

passed="$(grep -c '^--- PASS: TestMembershipContract' <<<"$output" || true)"

if ((status != 0)); then
    printf '%s\n' "$output" >&2
    printf 'FAIL: membership contract tests exited with status %d\n' "$status" >&2
    exit 1
fi

if ((passed < expected_tests)); then
    printf '%s\n' "$output" >&2
    printf 'FAIL: %d top-level tests passed, expected %d\n' "$passed" "$expected_tests" >&2
    exit 1
fi

printf '%d membership contract tests passed\n' "$passed"
