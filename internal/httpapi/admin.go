package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
)

// Administration rechecks current access in the storage operation.
type Administration interface {
	Members(context.Context, [32]byte, string) ([]access.Member, error)
	Events(context.Context, [32]byte, string) ([]access.Event, error)
	ChangeRoles(context.Context, [32]byte, access.ChangeRoles) (int64, error)
}

func adminStatus(err error) int {
	switch {
	case errors.Is(err, access.ErrForbidden):
		return 403
	case errors.Is(err, access.ErrConflict):
		return 409
	case errors.Is(err, access.ErrStale):
		return 412
	case errors.Is(err, access.ErrInvalid):
		return 422
	case errors.Is(err, access.ErrNotFound):
		return 404
	default:
		return authStatus(err)
	}
}

func (s *server) authorized(w http.ResponseWriter, r *http.Request, office uuid.UUID, permission string) bool {
	p, ok := s.current(w, r)
	if !ok {
		return false
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || (r.Method == http.MethodGet && (len(q) != 1 || len(q["officeId"]) != 1)) || (r.Method == http.MethodPut && r.URL.RawQuery != "") {
		fail(w, 400)
		return false
	}
	if !p.Allows(office.String(), permission) {
		fail(w, 403)
		return false
	}
	return true
}

func sessionHash(r *http.Request) [32]byte { return sha256.Sum256([]byte(token(r, sessionCookie))) }

func (s *server) ListMembers(w http.ResponseWriter, r *http.Request, params ListMembersParams) {
	if !s.authorized(w, r, params.OfficeId, "grants.manage") {
		return
	}
	rows, err := s.admin.Members(r.Context(), sessionHash(r), params.OfficeId.String())
	if err != nil {
		fail(w, reportStatus(w, adminStatus(err), err))
		return
	}
	members := make([]Member, len(rows))
	for i, row := range rows {
		id, err := uuid.Parse(row.StaffID)
		if err != nil {
			fail(w, 503)
			return
		}
		members[i] = Member{StaffId: id, Ended: row.Ended, Version: row.Version, DisplayName: row.DisplayName, Roles: append([]string{}, row.Roles...)}
	}
	respond(w, 200, members)
}

func (s *server) ListEvents(w http.ResponseWriter, r *http.Request, params ListEventsParams) {
	if !s.authorized(w, r, params.OfficeId, "audit.read") {
		return
	}
	rows, err := s.admin.Events(r.Context(), sessionHash(r), params.OfficeId.String())
	if err != nil {
		fail(w, reportStatus(w, adminStatus(err), err))
		return
	}
	events := make([]AuditEvent, len(rows))
	for i, row := range rows {
		id, err := uuid.Parse(row.ID)
		if err != nil {
			fail(w, 503)
			return
		}
		events[i] = AuditEvent{Id: id, Action: row.Action, Outcome: row.Outcome, OccurredAt: row.OccurredAt}
	}
	respond(w, 200, events)
}

// Decode exactly one roles field. Reject duplicate keys and case aliases,
// since an accidental empty list would terminate access.
func decodeRoles(body io.Reader) ([]string, int) {
	d := json.NewDecoder(body)
	next := func(want any) bool { v, err := d.Token(); return err == nil && v == want }
	var roles []string
	if !next(json.Delim('{')) || !next("roles") || d.Decode(&roles) != nil || roles == nil || !next(json.Delim('}')) {
		return nil, 400
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, 400
	}
	seen := map[string]bool{}
	for _, role := range roles {
		if role == "" {
			return nil, 400
		}
		if seen[role] {
			return nil, 422
		}
		seen[role] = true
	}
	return roles, 0
}

func (s *server) ChangeRoles(w http.ResponseWriter, r *http.Request, office, staff uuid.UUID, params ChangeRolesParams) {
	if !s.authorized(w, r, office, "grants.manage") {
		return
	}
	if subtle.ConstantTimeCompare([]byte(params.XCSRFToken), []byte(csrf(token(r, sessionCookie)))) != 1 {
		fail(w, 403)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		fail(w, 415)
		return
	}
	tag := params.IfMatch
	if len(tag) < 3 {
		fail(w, 400)
		return
	}
	version, err := strconv.ParseInt(tag[1:len(tag)-1], 10, 64)
	key := params.IdempotencyKey
	if err != nil || version <= 0 || tag != strconv.Quote(strconv.FormatInt(version, 10)) || key.Version() != 4 || key.Variant() != uuid.RFC4122 || r.Header.Get("Idempotency-Key") != key.String() {
		fail(w, 400)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, 413)
		} else {
			fail(w, 400)
		}
		return
	}
	roles, status := decodeRoles(bytes.NewReader(body))
	if status != 0 {
		fail(w, status)
		return
	}
	result, err := s.admin.ChangeRoles(r.Context(), sessionHash(r), access.ChangeRoles{OfficeID: office.String(), StaffID: staff.String(), Version: version, Key: key.String(), RequestID: w.Header().Get("X-Request-ID"), Roles: roles})
	if err != nil {
		fail(w, reportStatus(w, adminStatus(err), err))
		return
	}
	respond(w, 200, RoleResult{Version: result})
}
