//go:build integration && scale

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/authtest"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/command"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// All clients share the same server, connection pool and global rate limits.
// Only the external identity provider is replaced with synthetic identities.
type scaleProvider struct {
	authtest.Provider
	identities map[string]access.Identity
}

func (p scaleProvider) Exchange(ctx context.Context, code, verifier, nonce string) (access.Identity, error) {
	return (authtest.Provider{Code: code, Identity: p.identities[code]}).Exchange(ctx, code, verifier, nonce)
}

func scaleLogin(t *testing.T, pool *pgxpool.Pool, actors []scaleActor, stats *scaleStats) {
	t.Helper()
	provider := scaleProvider{identities: make(map[string]access.Identity)}
	for _, a := range actors {
		provider.identities[a.subject] = access.Identity{Issuer: "https://login.invalid", Subject: a.subject, MFA: true}
	}
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	sessions, store := postgres.NewSessions(pool), postgres.New(pool)
	h, err := New("https://"+server.Listener.Addr().String(), provider, sessions, sessions, store, store, command.New(pool))
	require.NoError(t, err)
	h.UseDocuments(pool)
	server.Config.Handler = stats.handler(h)
	server.StartTLS()
	// Pace login separately from measurement and use real distinct TCP peers.
	for i := range actors {
		if i > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		a := &actors[i]
		transport := server.Client().Transport.(*http.Transport).Clone()
		local := &net.TCPAddr{IP: net.IPv4(127, 0, 0, byte(i+2))}
		transport.DialContext = (&net.Dialer{LocalAddr: local}).DialContext
		t.Cleanup(transport.CloseIdleConnections)
		jar, err := cookiejar.New(nil)
		require.NoError(t, err)
		b := &runtimeBrowser{base: server.URL, client: &http.Client{
			Transport: transport, Jar: jar, Timeout: 35 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}
		login := b.get(t, "/auth/login", http.StatusFound, nil)
		target, err := url.Parse(login.Get("Location"))
		require.NoError(t, err)
		b.get(t, "/auth/callback?code="+url.QueryEscape(a.subject)+"&state="+url.QueryEscape(target.Query().Get("state")), http.StatusSeeOther, nil)
		var me Employee
		b.get(t, "/api/v1/me", http.StatusOK, &me)
		require.NotNil(t, me.StaffId)
		require.Equal(t, a.staffID, me.StaffId.String())
		require.Len(t, me.Offices, 1)
		require.Equal(t, a.officeID, me.Offices[0].Id.String())
		require.NotEmpty(t, me.CsrfToken)
		b.token = me.CsrfToken
		a.browser = b
	}
}

func TestEmployeeScale(t *testing.T) {
	var stats scaleStats
	var plans scalePlans
	actors := scaleSeed(t, &stats, &plans)
	require.Len(t, actors, 25)
	// Each five requests include one time write. Three requests per second
	// per employee offer 75 requests per second to the shared server.
	warm, measure := 180, 900
	if os.Getenv("SURVEYOS_SCALE_SMOKE") == "1" {
		t.Log("Smoke run only")
		warm, measure = 5, 10
	}
	scalePhase(t, actors, &stats, warm, false)
	scalePhase(t, actors, &stats, measure, true)
	plans.explain(t)
}

type scaleStats struct {
	mu       sync.Mutex
	handlers sync.WaitGroup
	scaleSamples
}

// Measure the complete application handler, including authentication and audit.
// Keep setup requests out of both phases.
func (s *scaleStats) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.handlers.Add(1)
		defer s.handlers.Done()
		start := time.Now()
		next.ServeHTTP(w, r)
		elapsed := time.Since(start)
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case r.URL.Path == "/api/v1/dashboard":
			s.reads = append(s.reads, elapsed)
		case strings.HasSuffix(r.URL.Path, "/commands/time.create"):
			s.writes = append(s.writes, elapsed)
		}
	})
}

type scaleSamples struct {
	reads, writes []time.Duration
}

func scalePhase(t *testing.T, actors []scaleActor, stats *scaleStats, count int, measured bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	start := time.Now()
	for i := range actors {
		wg.Go(func() {
			for j := range count {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Until(start.Add(time.Duration(j) * time.Second / 3))):
				}
				write := (i+j)%5 == 0
				if err := actors[i].scaleRequest(ctx, write); err != nil {
					t.Errorf("employee %d request %d: %v", i, j, err)
					cancel()
					return
				}
			}
		})
	}
	wg.Wait()
	require.NoError(t, ctx.Err())
	// A client can finish reading a flushed response before the handler returns.
	stats.handlers.Wait()
	wait, err := scaleRemaining(count, time.Since(start))
	require.NoError(t, err)
	time.Sleep(wait)
	elapsed := time.Since(start)
	stats.mu.Lock()
	all := stats.scaleSamples
	stats.scaleSamples = scaleSamples{}
	stats.mu.Unlock()
	require.Len(t, all.writes, len(actors)*count/5)
	require.Len(t, all.reads, len(all.writes)*4)
	t.Logf("measured=%t clients=%d interval=%s requests/s=%.2f", measured, len(actors), elapsed, float64(count*len(actors))/elapsed.Seconds())
	report := func(operation string, durations []time.Duration, limit time.Duration) {
		slices.Sort(durations)
		p95 := durations[(len(durations)*95+99)/100-1]
		t.Logf("%s count=%d server p95=%s max=%s", operation, len(durations), p95, durations[len(durations)-1])
		if measured && p95 >= limit {
			t.Errorf("%s p95 must be under %s", operation, limit)
		}
	}
	report("dashboard", all.reads, 500*time.Millisecond)
	report("time.create", all.writes, time.Second)
}

func (a *scaleActor) scaleRequest(ctx context.Context, write bool) error {
	b := a.browser
	method, path, body := http.MethodGet, "/api/v1/dashboard?officeId="+a.officeID, ""
	if write {
		method, path = http.MethodPost, "/api/v1/offices/"+a.officeID+"/commands/time.create"
		// Seed entries are in 2020. Use consecutive nonoverlapping minutes.
		start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(a.workedMinutes) * time.Minute)
		body = fmt.Sprintf(`{"id":"%s","input":{"activity":"field","startedAt":"%s","minutes":1,"billable":true}}`, a.projectID, start.Format(time.RFC3339))
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, strings.NewReader(body))
	if err != nil {
		return err
	}
	if write {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", b.base)
		req.Header.Set("X-CSRF-Token", b.token)
		req.Header.Set("Idempotency-Key", uuid.NewString())
		req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, a.version))
	}
	res, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-Request-ID") == "" {
		return fmt.Errorf("%s returned HTTP %d or missing response headers", method, res.StatusCode)
	}
	decoder := json.NewDecoder(res.Body)
	decoder.DisallowUnknownFields()
	if write {
		var r work.Result
		if err := decoder.Decode(&r); err != nil {
			return err
		}
		if r.ID != a.projectID || r.Version != a.version+1 {
			return errors.New("wrong project or version")
		}
		a.version = r.Version
		a.workedMinutes++
		return nil
	}
	var d work.Dashboard
	if err := decoder.Decode(&d); err != nil {
		return err
	}
	if d.OfficeID != a.officeID || d.Total != len(a.assigned) || len(d.Rows) == 0 ||
		d.PersonalEffort == nil || d.PersonalEffort.WorkedMinutes != a.workedMinutes ||
		d.DueLeadCount != nil || len(d.LeadReminders) != 0 || d.OpenVisits != 0 || len(d.OngoingVisits) != 0 || d.NextVisit != nil {
		return errors.New("unexpected employee dashboard scope or totals")
	}
	for _, job := range append(d.Rows, d.Recent...) {
		if !a.assigned[job.ID] {
			return errors.New("unassigned project returned")
		}
	}
	return nil
}
