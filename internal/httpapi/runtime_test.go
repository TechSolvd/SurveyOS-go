//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/authtest"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/command"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Only the synthetic PostgreSQL container provides the socket and migrated template.
// Use separate connections for fixture inspection and the least-privilege server.
func runtimeDatabase(t *testing.T) (owner, runtime *pgxpool.Pool) {
	t.Helper()
	connect := func(options string) *pgxpool.Pool {
		t.Helper()
		pool, err := pgxpool.New(t.Context(), "host=/var/run/postgresql sslmode=disable "+options)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
	admin := connect("dbname=postgres user=postgres")
	create := func(statement, cleanup string) {
		t.Helper()
		if _, err := admin.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec(context.Background(), cleanup); err != nil {
				t.Error(err)
			}
		})
	}
	create("CREATE ROLE e1_http_runtime LOGIN", "DROP ROLE e1_http_runtime")
	create("CREATE DATABASE e1_http TEMPLATE surveyos", "DROP DATABASE e1_http")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "psql", "-X", "-v", "ON_ERROR_STOP=1", "-v", "runtime=e1_http_runtime", "-U", "postgres", "-d", "e1_http", "-f", filepath.Join(filepath.Dir(binary), "runtime.sql"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runtime grants: %v, %s", err, output)
	}
	return connect("dbname=e1_http user=postgres"), connect("dbname=e1_http user=e1_http_runtime")
}

type runtimeBrowser struct {
	base, token string
	client      *http.Client
}

// Follow only our callback, never the external authorization URL.
func loginRuntime(t *testing.T, pool *pgxpool.Pool, subject string) *runtimeBrowser {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	provider := authtest.Provider{Code: "ok", Identity: access.Identity{Issuer: "https://login.invalid", Subject: subject, MFA: true}}
	sessions, store := postgres.NewSessions(pool), postgres.New(pool)
	h, err := New("https://"+server.Listener.Addr().String(), provider, sessions, sessions, store, store, command.New(pool))
	if err != nil {
		t.Fatal(err)
	}
	h.UseDocuments(pool)
	server.Config.Handler = h
	server.StartTLS()
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &runtimeBrowser{base: server.URL, client: client}
	login := b.get(t, "/auth/login", 302, nil)
	target, err := url.Parse(login.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	callback := "/auth/callback?code=ok&state=" + url.QueryEscape(target.Query().Get("state"))
	b.get(t, callback, 303, nil)
	var me Employee
	b.get(t, "/api/v1/me", 200, &me)
	if me.DisplayName != subject || me.CsrfToken == "" || len(me.Offices) != 1 || me.Offices[0].Id.String() != office {
		t.Fatal("unexpected employee session")
	}
	b.token = me.CsrfToken
	return b
}

func (b *runtimeBrowser) get(t *testing.T, path string, status int, out any) http.Header {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, b.base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return b.send(t, req, status, out)
}

func (b *runtimeBrowser) send(t *testing.T, req *http.Request, status int, out any) http.Header {
	t.Helper()
	res, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != status || res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-Request-ID") == "" {
		t.Fatalf("%s %s: expected %d with correlation and no-store, got %d", req.Method, req.URL.Path, status, res.StatusCode)
	}
	if out != nil {
		decoder := json.NewDecoder(res.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	return res.Header
}

func (b *runtimeBrowser) replace(t *testing.T, target, key, body string, status int) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, b.base+"/api/v1/offices/"+office+"/members/"+target+"/roles", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", b.base)
	req.Header.Set("X-CSRF-Token", b.token)
	req.Header.Set("If-Match", `"1"`)
	req.Header.Set("Idempotency-Key", key)
	var result RoleResult
	var out any
	if status == 200 {
		out = &result
	}
	header := b.send(t, req, status, out)
	if status == 200 && result.Version != 2 {
		t.Errorf("expected committed version 2, got %d", result.Version)
	}
	return header.Get("X-Request-ID")
}

func TestPostgresRuntime(t *testing.T) {
	ctx := t.Context()
	owner, runtime := runtimeDatabase(t)
	check := func(pool *pgxpool.Pool, query string, args ...any) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, query, args...).Scan(&ok); err != nil || !ok {
			t.Fatalf("failed check %s: %v", query, err)
		}
	}
	if !postgres.Ready(ctx, runtime) || postgres.Ready(ctx, owner) {
		t.Fatal("expected only restricted runtime ready")
	}
	for _, grant := range []string{
		"UPDATE (revoked_at) ON sessions", "UPDATE (last_used_at) ON sessions",
		"UPDATE (ended_at) ON memberships", "UPDATE (version) ON offices", "UPDATE (version) ON staff",
		"INSERT ON role_grants", "DELETE ON role_grants", "DELETE ON command_receipts",
		"UPDATE (stage) ON projects", "INSERT (fee) ON proposal_revisions",
		"UPDATE (status) ON proposal_revisions", "INSERT (version_id) ON document_evidence",
		"EXECUTE ON FUNCTION accept_proposal_number(uuid,bigint)",
		"INSERT (amount) ON invoices", "UPDATE (status) ON invoices", "SELECT ON invoice_balances",
		"INSERT (amount) ON payments", "UPDATE (reversed_by) ON payments",
		"UPDATE (status) ON research_items", "UPDATE (allowed_percent) ON area_limits",
		"SELECT (action) ON audit_events", "SELECT ON employee_scope",
	} {
		if _, err := owner.Exec(ctx, "REVOKE "+grant+" FROM e1_http_runtime"); err != nil {
			t.Fatal(err)
		}
		if postgres.Ready(ctx, runtime) {
			t.Fatal("ready without", grant)
		}
		if _, err := owner.Exec(ctx, "GRANT "+grant+" TO e1_http_runtime"); err != nil {
			t.Fatal(err)
		}
		if !postgres.Ready(ctx, runtime) {
			t.Fatal("not ready after restoring", grant)
		}
	}
	check(runtime, `SELECT current_user='e1_http_runtime'
        AND NOT has_column_privilege('audit_events','change_facts','SELECT')
        AND NOT has_table_privilege('audit_events','UPDATE,DELETE,TRUNCATE')
        AND NOT has_column_privilege('external_identities','subject','UPDATE')`)
	seed := runtimeFixtures(t, owner)
	adminID := seed("Dee Test", "administrator")
	target := seed("Ada Test", "employee")
	seed("Ari Test", "auditor")
	admin := loginRuntime(t, runtime, "Dee Test")
	employee := loginRuntime(t, runtime, "Ada Test")
	auditor := loginRuntime(t, runtime, "Ari Test")
	check(owner, "SELECT count(*)=3 FROM audit_events WHERE action='session.open' AND outcome='success'")
	employee.get(t, "/api/v1/dashboard?officeId="+office, 200, nil)
	admin.get(t, "/api/v1/audit?officeId="+office, 403, nil)
	auditor.get(t, "/api/v1/members?officeId="+office, 403, nil)
	var members []Member
	admin.get(t, "/api/v1/members?officeId="+office, 200, &members)
	if len(members) != 3 {
		t.Fatal("expected three office members")
	}
	const change = `{"roles":["billing"]}`
	malformed := admin.replace(t, "not-a-uuid", uuid.NewString(), change, 400)
	check(owner, `SELECT count(*)=1 FROM audit_events WHERE request_id=$1::text::uuid AND target_id IS NULL AND outcome='failed'`, malformed)
	denied := employee.replace(t, target, uuid.NewString(), change, 403)
	check(owner, `SELECT count(*)=1 FROM audit_events WHERE action='grants.replace' AND outcome='denied'
        AND request_id=$1::text::uuid AND actor_id=$2::text::uuid AND office_id=$3::text::uuid`, denied, target, office)
	check(owner, "SELECT NOT EXISTS (SELECT FROM command_receipts)")
	key := uuid.NewString()
	accepted := admin.replace(t, target, key, change, 200)
	employee.get(t, "/api/v1/me", 401, nil)
	admin.replace(t, target, key, change, 200)
	admin.replace(t, target, key, `{"roles":[]}`, 409)
	admin.replace(t, target, uuid.NewString(), change, 412)
	check(owner, `SELECT count(*)=1 AND bool_and(result_version=2 AND request_key=$1 AND staff_id=$2::text::uuid)
        FROM command_receipts`, key, adminID)
	check(owner, `SELECT count(*)=1 AND bool_and(request_id=$1::text::uuid AND target_id=$2::text::uuid AND target_version=2)
        FROM audit_events WHERE action='grants.replace' AND outcome='success'`, accepted, target)
	check(owner, `SELECT version=2 AND (SELECT array_agg(role_code) FROM role_grants WHERE staff_id=staff.id)=ARRAY['billing']
        FROM staff WHERE id=$1::text::uuid`, target)
	var events []AuditEvent
	auditor.get(t, "/api/v1/audit?officeId="+office, 200, &events)
	var changed, blocked int
	for _, e := range events {
		if e.Action == "grants.replace" {
			switch e.Outcome {
			case "success":
				changed++
			case "denied":
				blocked++
			}
		}
	}
	if changed != 1 || blocked < 1 {
		t.Fatalf("unexpected scoped events: %d changes, %d denied", changed, blocked)
	}
}

func runtimeFixtures(t *testing.T, owner *pgxpool.Pool) func(string, string) string {
	t.Helper()
	ctx := t.Context()
	if _, err := owner.Exec(ctx, "INSERT INTO offices(id,code,name,time_zone) VALUES ($1::text::uuid,'N','North','UTC')", office); err != nil {
		t.Fatal(err)
	}
	seed := func(name, role string) string {
		t.Helper()
		var id string
		err := owner.QueryRow(ctx, `WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id),
            identity AS (INSERT INTO external_identities(issuer,subject,user_id) SELECT 'https://login.invalid',$1,id FROM u),
            s AS (INSERT INTO staff(user_id,display_name) SELECT id,$1 FROM u RETURNING id),
            m AS (INSERT INTO memberships(office_id,staff_id) SELECT $2::text::uuid,id FROM s RETURNING office_id,staff_id)
            INSERT INTO role_grants SELECT office_id,staff_id,$3 FROM m RETURNING staff_id::text`, name, office, role).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	return seed
}
