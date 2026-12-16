//go:build integration

package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/vault"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// The owner seeds isolated state and exercises failure paths. Every service
// call, including worker claims and publication, uses restricted grants.
type vaultFixture struct {
	t       *testing.T
	owner   *pgxpool.Pool
	service *vault.Service
	admin   string
	hash    [32]byte
	version int64
}

func newVaultFixture(t *testing.T) *vaultFixture {
	t.Helper()
	t.Setenv("SURVEYOS_STORAGE_ROOT", t.TempDir())
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	admin := seed("Vault Admin", "administrator")
	loginRuntime(t, pool, "Vault Admin")
	var digest []byte
	require.NoError(t, owner.QueryRow(t.Context(), "SELECT token_hash FROM sessions WHERE staff_id=$1", admin).Scan(&digest))
	f := &vaultFixture{t: t, owner: owner, service: &vault.Service{Pool: pool}, admin: admin, hash: [32]byte(digest), version: 1}
	// An administrator role in one office does not confer system privileges.
	_, err := f.service.Status(t.Context(), f.hash)
	require.ErrorIs(t, err, access.ErrForbidden)
	f.exec("INSERT INTO storage_administrators VALUES($1)", admin)
	return f
}

func (f *vaultFixture) exec(sql string, args ...any) {
	f.t.Helper()
	_, err := f.owner.Exec(f.t.Context(), sql, args...)
	require.NoError(f.t, err)
}
func (f *vaultFixture) check(sql string, args ...any) {
	f.t.Helper()
	var ok bool
	require.NoError(f.t, f.owner.QueryRow(f.t.Context(), sql, args...).Scan(&ok))
	require.True(f.t, ok, sql)
}
func (f *vaultFixture) change(c vault.Command) string {
	f.t.Helper()
	r, err := f.service.Change(f.t.Context(), f.hash, c, f.version, uuid.NewString(), uuid.NewString())
	require.NoError(f.t, err, c.Action)
	f.version++
	require.Equal(f.t, f.version, r.Version)
	return r.ID
}
func (f *vaultFixture) conflict(c vault.Command) {
	f.t.Helper()
	_, err := f.service.Change(f.t.Context(), f.hash, c, f.version, uuid.NewString(), uuid.NewString())
	require.ErrorIs(f.t, err, access.ErrConflict, c.Action)
}
func (f *vaultFixture) status() vault.Status {
	f.t.Helper()
	state, err := f.service.Status(f.t.Context(), f.hash)
	require.NoError(f.t, err)
	require.Equal(f.t, f.version, state.Version)
	return state
}
func (f *vaultFixture) local(bucket string) string {
	f.t.Helper()
	id := f.change(vault.Command{Action: "create", Name: bucket, Kind: "local", Bucket: bucket})
	f.conflict(vault.Command{Action: "enable", ID: id})
	f.change(vault.Command{Action: "probe", ID: id})
	f.change(vault.Command{Action: "enable", ID: id})
	return id
}

func TestVaultAdministration(t *testing.T) {
	f := newVaultFixture(t)
	ctx := t.Context()
	t.Setenv("SURVEYOS_STORAGE_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	c := vault.Command{Action: "create", Name: "Private", Kind: "s3", Bucket: "records", Endpoint: "https://s3.example.invalid", Region: "auto", AccessKey: "fixture-id", SecretKey: "fixture-secret"}
	key := uuid.NewString()
	run := func() (vault.Result, error) {
		return f.service.Change(ctx, f.hash, c, 1, key, uuid.NewString())
	}
	f.exec("ALTER TABLE audit_events ADD CONSTRAINT reject_creation CHECK(action<>'storage.create') NOT VALID")
	_, err := run()
	require.Error(t, err)
	f.exec("ALTER TABLE audit_events DROP CONSTRAINT reject_creation")
	f.check("SELECT count(*)=0 FROM command_receipts WHERE operation='storage.manage'")
	require.Empty(t, f.status().Backends)
	first, err := run()
	require.NoError(t, err)
	f.version++
	again, err := run()
	require.NoError(t, err)
	require.Equal(t, first, again)
	c.SecretKey = "changed"
	_, err = run()
	require.ErrorIs(t, err, access.ErrConflict)
	state := f.status()
	require.Len(t, state.Backends, 1)
	duplicate := c
	duplicate.Endpoint += ":443/"
	f.conflict(duplicate)
	wire, err := json.Marshal(state)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "fixture-")
	f.check("SELECT position('fixture-'::bytea in credentials)=0 AND credentials IS NOT NULL FROM storage_backends")
	f.check("SELECT count(*)=1 AND bool_and(row_to_json(a)::text NOT LIKE '%fixture-%') FROM audit_events a WHERE action='storage.create'")
	_, err = f.service.Open(ctx, first.ID)
	require.NoError(t, err)
	f.exec("UPDATE storage_backends SET bucket='tampered'")
	_, err = f.service.Open(ctx, first.ID)
	require.ErrorIs(t, err, access.ErrUnavailable)
	f.exec("UPDATE role_grants SET role_code='employee' WHERE staff_id=$1", f.admin)
	_, err = f.service.Status(ctx, f.hash)
	require.ErrorIs(t, err, access.ErrForbidden)
	f.exec("UPDATE role_grants SET role_code='administrator' WHERE staff_id=$1", f.admin)
	f.exec("DELETE FROM storage_administrators")
	c.SecretKey = "fixture-secret"
	_, err = run()
	require.ErrorIs(t, err, access.ErrForbidden)
}

func TestVaultConcurrentPrimary(t *testing.T) {
	f := newVaultFixture(t)
	ctx := t.Context()
	f.local("initial")
	candidates := []string{f.local("candidate-one"), f.local("candidate-two")}
	results := make(chan error, len(candidates))
	for _, id := range candidates {
		go func() {
			_, err := f.service.Change(ctx, f.hash, vault.Command{Action: "primary", ID: id}, f.version, uuid.NewString(), uuid.NewString())
			results <- err
		}()
	}
	require.ElementsMatch(t, []error{nil, access.ErrStale}, []error{<-results, <-results})
	f.version++
	f.status()
	f.check("SELECT count(*)=1 AND bool_and(id IN ($1,$2)) FROM storage_backends WHERE is_primary", candidates[0], candidates[1])
}

func TestVaultMigration(t *testing.T) {
	f := newVaultFixture(t)
	ctx := t.Context()
	src, dst := f.local("source"), f.local("destination")
	f.check("SELECT count(*)=1 AND bool_and(id=$1) FROM storage_backends WHERE is_primary", src)
	f.conflict(vault.Command{Action: "disable", ID: src})
	f.change(vault.Command{Action: "primary", ID: dst})
	f.change(vault.Command{Action: "disable", ID: src})
	f.check("SELECT count(*)=1 AND bool_and(id=$1) FROM storage_backends WHERE is_primary", dst)

	f.seedVersion(src)
	f.conflict(vault.Command{Action: "retire", ID: src})
	start := vault.Command{Action: "migrate", ID: src, Destination: dst}
	f.exec("INSERT INTO document_uploads(object_key,backend_id) VALUES('pending',$1)", src)
	f.conflict(start)
	f.exec("DELETE FROM document_uploads")
	job := f.change(start)
	f.conflict(start)
	// An operator pause during the last permitted copy must not spend it.
	f.exec("UPDATE storage_jobs SET attempts=4,lease=gen_random_uuid() WHERE id=$1", job)
	f.change(vault.Command{Action: "pause", ID: job})
	require.Equal(t, 3, f.status().Jobs[0].Attempts)
	f.exec("UPDATE storage_jobs SET attempts=0 WHERE id=$1", job)
	f.conflict(vault.Command{Action: "disable", ID: dst})
	f.conflict(vault.Command{Action: "retire", ID: src})
	require.NoError(t, f.service.Migrate(ctx))
	require.Equal(t, "paused", f.status().Jobs[0].State)
	f.change(vault.Command{Action: "resume", ID: job})

	// Force due times instead of sleeping. A missing source never publishes.
	due := func() { f.exec("UPDATE storage_jobs SET due_at=now()") }
	for i := 1; i <= 4; i++ {
		due()
		require.NoError(t, f.service.Migrate(ctx))
		status := f.status().Jobs[0]
		require.Equal(t, i, status.Attempts)
		require.Equal(t, "source_unavailable", status.Failure)
		require.Zero(t, status.Completed)
		f.check("SELECT due_at>now() FROM storage_jobs")
	}
	require.Equal(t, "failed", f.status().Jobs[0].State)
	f.check("SELECT backend_id=$1 FROM document_versions", src)
	f.change(vault.Command{Action: "retry", ID: job})

	source, err := f.service.Open(ctx, src)
	require.NoError(t, err)
	require.NoError(t, source.Put(ctx, "object", []byte("private")))
	// A same-size corrupt destination must never be accepted on retry.
	corrupt := filepath.Join(os.Getenv("SURVEYOS_STORAGE_ROOT"), "destination", "object")
	require.NoError(t, os.WriteFile(corrupt, []byte("changed"), 0600))
	require.NoError(t, f.service.Migrate(ctx))
	require.Equal(t, "destination_integrity", f.status().Jobs[0].Failure)
	f.check("SELECT backend_id=$1 FROM document_versions", src)
	require.NoError(t, os.Remove(corrupt))

	// Fail after the verified copy. The transaction must roll back all three
	// writes, leaving the lease and object to recover after a process interruption.
	due()
	f.exec("ALTER TABLE audit_events ADD CONSTRAINT reject_completion CHECK(outcome<>'complete') NOT VALID")
	require.Error(t, f.service.Migrate(ctx))
	f.exec("ALTER TABLE audit_events DROP CONSTRAINT reject_completion")
	f.check("SELECT backend_id=$1 FROM document_versions", src)
	f.check("SELECT count(*)=0 FROM storage_retained")
	f.check("SELECT completed=0 AND lease IS NOT NULL FROM storage_jobs")
	due()
	results := make(chan error, 5)
	for range cap(results) {
		go func() { results <- f.service.Migrate(ctx) }()
	}
	for range cap(results) {
		require.NoError(t, <-results)
	}
	status := f.status().Jobs[0]
	require.Equal(t, "complete", status.State)
	require.Equal(t, int64(1), status.Completed)
	f.check("SELECT count(*)=1 FROM storage_retained WHERE backend_id=$1 AND job_id=$2 AND object_key='object'", src, job)
	f.check("SELECT count(*)=1 FROM audit_events WHERE target_id=$1 AND outcome='complete'", job)
	f.check("SELECT backend_id=$1 AND number=1 AND state='ready' AND object_key='object' FROM document_versions", dst)
	for _, id := range []string{src, dst} {
		store, err := f.service.Open(ctx, id)
		require.NoError(t, err)
		data, err := store.Get(ctx, "object", 7)
		require.NoError(t, err)
		require.Equal(t, "private", string(data))
	}
	f.change(vault.Command{Action: "retire", ID: src})
	require.Len(t, f.status().Backends, 1)
}

func (f *vaultFixture) seedVersion(src string) {
	f.t.Helper()
	digest := sha256.Sum256([]byte("private"))
	f.exec(`WITH c AS (
 INSERT INTO clients(office_id,name,kind,billing_address) VALUES($1,'Seed','organization','Street') RETURNING id
 ), p AS (
 INSERT INTO projects(office_id,client_id,job_number,name,service,site_address)
 SELECT $1,id,allocate_job_number(false),'Lot','boundary','Test Way' FROM c RETURNING id
 ), d AS (
 INSERT INTO documents(office_id,project_id,category,title) SELECT $1,id,'operational','Seed' FROM p RETURNING id
 )
 INSERT INTO document_versions(document_id,number,filename,mime,backend_id,object_key,sha256,size,created_by,state,scanned_at)
 SELECT id,1,'name.pdf','application/pdf',$2,'object',$3,7,$4,'ready',now() FROM d`, office, src, digest[:], f.admin)
}

func TestOrphanGraceAndReconciliation(t *testing.T) {
	f := newVaultFixture(t)
	id := f.local("grace")
	f.exec("INSERT INTO document_uploads(object_key,backend_id,created_at) VALUES('expired',$1,now()-interval '2 hours'),('live',$1,now())", id)
	for range 2 {
		require.NoError(t, f.service.Reconcile(t.Context()))
	}
	f.check("SELECT count(*)=1 AND bool_and(object_key='live') FROM document_uploads")
	f.check("SELECT count(*)=1 AND bool_and(object_key='expired') FROM storage_orphans")
	f.check("SELECT count(*)=1 FROM audit_events WHERE action='storage.reconcile'")
}

func TestVaultInspect(t *testing.T) {
	f := newVaultFixture(t)
	id := f.local("inspection")
	f.seedVersion(id)
	inspect := func() vault.Backend {
		f.exec("UPDATE document_versions SET check_after=now()")
		require.NoError(t, f.service.Inspect(t.Context()))
		return f.status().Backends[0]
	}
	require.EqualValues(t, 1, inspect().Unavailable)
	path := filepath.Join(os.Getenv("SURVEYOS_STORAGE_ROOT"), "inspection", "object")
	require.NoError(t, os.WriteFile(path, []byte("damaged"), 0600))
	require.EqualValues(t, 1, inspect().Corrupt)
	require.NoError(t, os.WriteFile(path, []byte("private"), 0600))
	require.EqualValues(t, 1, inspect().Verified)
	f.check("SELECT count(*)=3 FROM audit_events WHERE action='storage.inspect'")
}
