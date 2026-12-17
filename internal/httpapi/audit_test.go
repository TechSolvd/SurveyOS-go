package httpapi

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/stretchr/testify/require"
)

type failureRecorder struct{ events []access.Failure }

func (a *failureRecorder) Failure(_ context.Context, event access.Failure) error {
	a.events = append(a.events, event)
	return nil
}

func TestOfficeReadFailureAudit(t *testing.T) {
	s, f := setup(t, true)
	raw := randomToken()
	hash := sha256.Sum256([]byte(raw))
	f.sessions[hash] = true
	cookie := &http.Cookie{Name: sessionCookie, Value: raw}
	const other = "88888888-8888-4888-8888-888888888888"
	for _, tc := range []struct {
		path, action, scope, outcome, reason string
		status                               int
	}{
		{"/visits?officeId=" + other, "visits.read", other, "denied", "http_403", 403},
		{"/issues?officeId=" + other, "issues.read", other, "denied", "http_403", 403},
		{"/billable-effort?officeId=" + office + "&projectId=" + other, "billable-effort.read", office, "denied", "http_403", 403},
		{"/dashboard?queue=archive&officeId=" + other + "&q=private", "dashboard.read", other, "denied", "http_403", 403},
		{"/issues?officeId=" + office + "&unexpected=private", "issues.read", office, "failed", "http_400", 400},
	} {
		a := &failureRecorder{}
		s.audit = a
		res := request(t, s, "/api/v1"+tc.path, cookie, "", "", tc.status)
		require.NoError(t, res.Body.Close())
		require.Equal(t, []access.Failure{{
			RequestID: res.Header.Get("X-Request-ID"), SessionHash: hash, Action: tc.action,
			OfficeID: tc.scope, Outcome: tc.outcome, Reason: tc.reason,
		}}, a.events)
	}

	a := &failureRecorder{}
	s.audit = a
	res := request(t, s, "/api/v1/dashboard?officeId="+office, cookie, "", "", 200)
	require.NoError(t, res.Body.Close())
	require.Empty(t, a.events)
}

// Reject at the origin boundary to exercise the failure observer even when
// the handler never runs. Every command, including archive and restore, uses
// its allowlisted action. Unknown path components must never become labels.
func TestCommandFailureAudit(t *testing.T) {
	check := func(action string) []access.Failure {
		s, _ := setup(t, true)
		a := &failureRecorder{}
		s.audit = a
		r := httptest.NewRequest(http.MethodPost, origin+"/api/v1/offices/"+office+"/commands/"+action, nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		require.Equal(t, http.StatusForbidden, w.Code)
		return a.events
	}
	for action := range shapes {
		events := check(action)
		require.Len(t, events, 1, "%s", action)
		require.Equal(t, action, events[0].Action)
		require.Equal(t, office, events[0].OfficeID)
		require.Equal(t, "denied", events[0].Outcome)
	}
	require.Empty(t, check("unknown-private-label"))
}
