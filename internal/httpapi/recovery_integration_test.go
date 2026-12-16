//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/documents"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/TechSolvd/SurveyOS-go/internal/vault"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// Take a coordinated backup with the synthetic writers quiesced. Restore
// into a new database and a separate private root. Include unbound keys so
// the reconciler can still identify interrupted uploads after recovery.
func restorePrivateSnapshot(t *testing.T, f *vaultFixture, worker string) (*pgxpool.Pool, time.Time) {
	t.Helper()
	ctx := t.Context()
	tables := []string{"offices", "memberships", "role_grants", "storage_administrators", "users", "staff", "external_identities", "sessions",
		"clients", "projects", "project_identifiers", "project_assignments", "recent_projects", "tasks", "project_history",
		"proposal_revisions", "audit_events", "command_receipts", "documents", "document_versions", "storage_backends", "document_uploads",
		"schedule_events", "event_assignments", "event_history", "time_entries", "invoices", "payments", "research_items", "issues"}
	manifest := proof(t, f.owner, tables...)
	aead := snapshotCipher(t)
	archive := make(map[string][]byte)
	capture := func(name string, b []byte) { archive[name] = aead.Seal(nil, nil, b, []byte(name)) }
	recoverBytes := func(name string) []byte {
		t.Helper()
		data, err := aead.Open(nil, nil, archive[name], []byte(name))
		require.NoError(t, err)
		return data
	}
	cutoff := time.Now()
	dump, err := exec.CommandContext(ctx, "pg_dump", "-U", "postgres", "-h", "/var/run/postgresql", "-Fc", "e1_http").Output()
	require.NoError(t, err)
	capture("metadata", dump)
	clear(dump)
	source := os.Getenv("SURVEYOS_STORAGE_ROOT")
	for _, bucket := range []string{"original", "replacement"} {
		entries, err := os.ReadDir(filepath.Join(source, bucket))
		require.NoError(t, err)
		for _, entry := range entries {
			require.True(t, entry.Type().IsRegular())
			name := filepath.Join(bucket, entry.Name())
			b, err := os.ReadFile(filepath.Join(source, name))
			require.NoError(t, err)
			capture(name, b)
		}
	}
	require.Len(t, archive, 4) // Metadata, two document versions and the interrupted upload.
	_, err = aead.Open(nil, nil, archive["metadata"], []byte("wrong inventory entry"))
	require.Error(t, err)
	// One late business row is outside this restore point. Unlike the business
	// row, the subsequent denial must be reapplied before reopening service.
	f.exec("INSERT INTO payments(invoice_id,amount,paid_on,reference,recorded_by) SELECT id,1,'2020-01-04','LATE',$1 FROM invoices", f.admin)
	request := uuid.NewString()
	disableAfterBackup(t, "e1_http", worker, request)
	f.exec("DELETE FROM storage_administrators WHERE staff_id=$1", f.admin)
	require.True(t, reconciled(t, f.owner, worker, request))
	f.check("SELECT count(*)=2 FROM payments")
	started := time.Now()
	dest := t.TempDir()
	for name := range archive {
		if name == "metadata" {
			continue
		}
		file := filepath.Join(dest, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0700))
		require.NoError(t, os.WriteFile(file, recoverBytes(name), 0600))
	}
	t.Setenv("SURVEYOS_STORAGE_ROOT", dest)
	f.exec("CREATE DATABASE e4_restored TEMPLATE template0")
	t.Cleanup(func() {
		_, err := f.owner.Exec(context.Background(), "DROP DATABASE e4_restored")
		require.NoError(t, err)
	})
	restore := exec.CommandContext(ctx, "pg_restore", "-U", "postgres", "-h", "/var/run/postgresql", "--exit-on-error", "-d", "e4_restored")
	restore.Stdin = bytes.NewReader(recoverBytes("metadata"))
	require.NoError(t, restore.Run())
	owner := exerciseDB(t, "e4_restored")
	require.Equal(t, manifest, proof(t, owner, tables...))
	tag, err := owner.Exec(ctx, "UPDATE sessions SET revoked_at=statement_timestamp() WHERE revoked_at IS NULL")
	require.NoError(t, err)
	require.EqualValues(t, 2, tag.RowsAffected())
	require.False(t, reconciled(t, owner, worker, request))
	disableAfterBackup(t, "e4_restored", worker, request)
	_, err = owner.Exec(ctx, "DELETE FROM storage_administrators WHERE staff_id=$1", f.admin)
	require.NoError(t, err)
	require.True(t, reconciled(t, owner, worker, request))
	var valid bool
	require.NoError(t, owner.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM sessions WHERE revoked_at IS NULL)
 AND NOT EXISTS(SELECT FROM current_employee_scope)
 AND EXISTS(SELECT FROM invoice_balances WHERE balance=300)
 AND NOT EXISTS(SELECT FROM payments WHERE reference='LATE')`).Scan(&valid))
	require.True(t, valid)
	restored, err := pgxpool.New(ctx, "host=/var/run/postgresql sslmode=disable dbname=e4_restored user=e1_http_runtime")
	require.NoError(t, err)
	t.Cleanup(restored.Close)
	require.True(t, postgres.Ready(ctx, restored))
	bindings, err := postgres.New(restored).Lookup(ctx, "https://login.invalid", "Recovery Employee")
	require.NoError(t, err)
	require.Empty(t, bindings)
	t.Logf("Synthetic restore point age at incident %s, one unrecovered payment, post-cutoff revocations reapplied", started.Sub(cutoff))
	return restored, started
}

func TestPrivateStorageRecovery(t *testing.T) {
	f := newVaultFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	old, next := f.local("original"), f.local("replacement")
	f.exec("INSERT INTO role_grants VALUES($1,$2,'coordinator')", office, f.admin)
	project := uuid.NewString()
	f.exec(`WITH client AS (INSERT INTO clients(office_id,kind,name,billing_address) VALUES($1,'person','Test','Example') RETURNING id)
 INSERT INTO projects(id,office_id,client_id,job_number,name,service,site_address)
 SELECT $2,$1,id,allocate_job_number(false),'Site','Test','Example' FROM client`, office, project)
	data := func(width int) []byte {
		var b bytes.Buffer
		require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, 1))))
		return b.Bytes()
	}
	original, replacement := data(1), data(2)
	q := documents.Query{OfficeID: office, ProjectID: project, Category: "operational", Title: "Site", Filename: "map.png", Key: uuid.NewString(), RequestID: uuid.NewString(), Expected: 1}
	files := documents.Store{Pool: f.service.Pool, Open: f.service.Open}
	// Interleave real commands at the remote boundary on independent connections.
	// The reservation pins the first upload even after another primary wins.
	inflight := files
	inflight.Open = func(ctx context.Context, id string) (storage.Store, error) {
		require.Equal(t, old, id)
		f.change(vault.Command{Action: "primary", ID: next})
		return f.service.Open(ctx, id)
	}
	first, err := inflight.Upload(ctx, f.hash, q, original)
	require.NoError(t, err)
	f.check("SELECT backend_id=$1 FROM document_versions WHERE id=$2", old, first.ID)
	f.exec("UPDATE document_versions SET state='ready',scanned_at=now() WHERE id=$1", first.ID)
	versions, version, err := files.List(ctx, f.hash, q)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	q.DocumentID, q.Expected, q.Key, q.RequestID = versions[0].DocumentID, version, uuid.NewString(), uuid.NewString()
	var second documents.Result
	inflight.Open = func(ctx context.Context, id string) (storage.Store, error) {
		require.Equal(t, next, id)
		winner := q
		winner.Key, winner.RequestID = uuid.NewString(), uuid.NewString()
		var err error
		second, err = files.Upload(ctx, f.hash, winner, replacement)
		require.NoError(t, err)
		return f.service.Open(ctx, id)
	}
	_, err = inflight.Upload(ctx, f.hash, q, data(3))
	require.ErrorIs(t, err, access.ErrStale)
	f.check("SELECT count(*)=1 FROM document_uploads")
	f.check("SELECT count(*)=2 FROM project_history")
	worker := recoverySubject(t, f, project)
	restored, started := restorePrivateSnapshot(t, f, worker)
	recovered := &vault.Service{Pool: restored}
	files = documents.Store{Pool: restored, Open: recovered.Open}
	_, _, err = files.List(ctx, f.hash, q)
	require.ErrorIs(t, err, access.ErrRejected)

	// Account for each revision separately, including unreleased bytes.
	for _, v := range []struct {
		id, backend, state string
		number             int
		data               []byte
	}{
		{first.ID, old, "ready", 1, original}, {second.ID, next, "quarantine", 2, replacement},
	} {
		var key string
		var sum []byte
		var size int64
		require.NoError(t, restored.QueryRow(ctx, `SELECT object_key,sha256,size FROM document_versions
  WHERE document_id=$1 AND id=$2 AND backend_id=$3 AND state=$4 AND number=$5`, q.DocumentID, v.id, v.backend, v.state, v.number).Scan(&key, &sum, &size))
		store, err := recovered.Open(ctx, v.backend)
		require.NoError(t, err)
		b, err := store.Get(ctx, key, size)
		require.NoError(t, err)
		digest := sha256.Sum256(b)
		require.Equal(t, sum, digest[:])
		require.EqualValues(t, size, len(b))
		require.Equal(t, v.data, b)
	}
	var intact bool
	require.NoError(t, restored.QueryRow(ctx, `SELECT count(*)=2 AND min(h.version)=2 AND max(h.version)=3
 FROM project_history h JOIN audit_events a ON a.id=h.event_id WHERE h.project_id=$1 AND a.action='document.upload'`, project).Scan(&intact))
	require.True(t, intact)
	// Only a fresh synthetic login can read the first version. System access
	// removed after the backup remains revoked, despite the office admin grant.
	loginRuntime(t, restored, "Vault Admin")
	var fresh []byte
	require.NoError(t, restored.QueryRow(ctx, "SELECT token_hash FROM sessions WHERE revoked_at IS NULL AND staff_id=$1", f.admin).Scan(&fresh))
	_, err = recovered.Status(ctx, [32]byte(fresh))
	require.ErrorIs(t, err, access.ErrForbidden)
	q.VersionID = second.ID
	file, err := files.Download(ctx, [32]byte(fresh), q)
	require.ErrorIs(t, err, access.ErrNotFound)
	require.Empty(t, file.Data)
	q.VersionID = first.ID
	file, err = files.Download(ctx, [32]byte(fresh), q)
	require.NoError(t, err)
	require.Equal(t, original, file.Data)
	t.Logf("Synthetic recovery through verified download took %s", time.Since(started))
	var key string
	require.NoError(t, restored.QueryRow(ctx, "SELECT object_key FROM document_versions WHERE id=$1", first.ID).Scan(&key))
	target := filepath.Join(os.Getenv("SURVEYOS_STORAGE_ROOT"), "original", key)
	damaged := bytes.Clone(original)
	damaged[0] ^= 1
	require.NoError(t, os.WriteFile(target, damaged, 0600))
	denied, err := files.Download(ctx, [32]byte(fresh), q)
	require.Error(t, err)
	require.Empty(t, denied.Data)
	require.NoError(t, os.Remove(target))
	denied, err = files.Download(ctx, [32]byte(fresh), q)
	require.Error(t, err)
	require.Empty(t, denied.Data)
}
