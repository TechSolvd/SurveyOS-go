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
func restorePrivateSnapshot(t *testing.T, f *vaultFixture) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	dump := filepath.Join(t.TempDir(), "metadata.dump")
	command := func(name string, args ...string) {
		t.Helper()
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		require.NoError(t, err, string(out))
	}
	command("pg_dump", "-U", "postgres", "-Fc", "-f", dump, "e1_http")
	source := os.Getenv("SURVEYOS_STORAGE_ROOT")
	backup := t.TempDir()
	copyBuckets := func(from, to string) {
		t.Helper()
		for _, bucket := range []string{"original", "replacement"} {
			require.NoError(t, os.Mkdir(filepath.Join(to, bucket), 0700))
			entries, err := os.ReadDir(filepath.Join(from, bucket))
			require.NoError(t, err)
			for _, entry := range entries {
				require.True(t, entry.Type().IsRegular())
				b, err := os.ReadFile(filepath.Join(from, bucket, entry.Name()))
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(filepath.Join(to, bucket, entry.Name()), b, 0600))
			}
		}
	}
	copyBuckets(source, backup)
	dest := t.TempDir()
	copyBuckets(backup, dest)
	t.Setenv("SURVEYOS_STORAGE_ROOT", dest)
	f.exec("CREATE DATABASE e4_restored TEMPLATE template0")
	t.Cleanup(func() {
		_, err := f.owner.Exec(context.Background(), "DROP DATABASE e4_restored")
		require.NoError(t, err)
	})
	command("pg_restore", "-U", "postgres", "--exit-on-error", "-d", "e4_restored", dump)
	command("psql", "-X", "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-d", "e4_restored", "-c",
		"UPDATE sessions SET revoked_at=statement_timestamp() WHERE revoked_at IS NULL")
	restored, err := pgxpool.New(ctx, "host=/var/run/postgresql sslmode=disable dbname=e4_restored user=e1_http_runtime")
	require.NoError(t, err)
	t.Cleanup(restored.Close)
	require.True(t, postgres.Ready(ctx, restored))
	return restored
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
	f.exec("DELETE FROM storage_administrators WHERE staff_id=$1", f.admin)
	restored := restorePrivateSnapshot(t, f)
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
	// removed before the backup remains revoked, despite the office admin grant.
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
}
