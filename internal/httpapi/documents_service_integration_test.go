//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/documents"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPrivateDocumentCommands(t *testing.T) {
	ctx := t.Context()
	owner, runtime := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := owner.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	check := func(sql string, args ...any) {
		t.Helper()
		var ok bool
		require.NoError(t, owner.QueryRow(ctx, "SELECT ("+sql+")", args...).Scan(&ok))
		require.True(t, ok, sql)
	}
	session := func(role string) (string, [32]byte) {
		t.Helper()
		staff := seed(role, role)
		key := sha256.Sum256([]byte(staff))
		exec(`INSERT INTO sessions(token_hash,identity_id,staff_id,staff_version,created_at,last_used_at,expires_at)
 SELECT $1,identity_id,staff_id,staff_version,now(),now(),now()+interval '1 hour' FROM employee_scope WHERE staff_id=$2`, key[:], staff)
		return staff, key
	}
	_, admin := session("coordinator")
	employee, worker := session("employee")
	_, billing := session("billing")
	backend, client, project := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec("INSERT INTO storage_backends(id,name,kind,bucket,enabled,is_primary) VALUES($1,'Local','local','private',true,true)", backend)
	exec("INSERT INTO clients(id,office_id,kind,name,billing_address) VALUES($1,$2,'person','Test','Example')", client, office)
	exec(`INSERT INTO projects(id,office_id,client_id,job_number,name,service,site_address)
 VALUES($1,$2,$3,allocate_job_number(false),'Site','Test','Example')`, project, office, client)
	exec("INSERT INTO project_assignments VALUES($1,$2,$3,'crew')", office, project, employee)
	root := t.TempDir()
	t.Setenv("SURVEYOS_STORAGE_ROOT", root)
	local, err := storage.Open(storage.Config{Kind: "local", Bucket: "private"})
	require.NoError(t, err)
	service := documents.Store{Pool: runtime, Open: func(context.Context, string) (storage.Store, error) { return local, nil }}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	q := documents.Query{OfficeID: office, ProjectID: project, Category: "operational", Title: "Map", Filename: "map.png", Key: uuid.NewString(), RequestID: uuid.NewString(), Expected: 1}

	// A late transaction error leaves only the reservation, never a visible version.
	exec("ALTER TABLE command_receipts ADD CONSTRAINT reject_file CHECK(false) NOT VALID")
	_, err = service.Upload(ctx, worker, q, b.Bytes())
	require.Error(t, err)
	exec("ALTER TABLE command_receipts DROP CONSTRAINT reject_file")
	check("SELECT count(*)=1 FROM document_uploads")
	check("SELECT count(*)=0 FROM documents")
	check("SELECT count(*)=0 FROM project_history")
	check("SELECT version=1 FROM projects WHERE id=$1", project)
	check("SELECT count(*)=0 FROM audit_events WHERE action='document.upload'")

	type outcome struct {
		result documents.Result
		err    error
	}
	ch := make(chan outcome, 3)
	for range cap(ch) {
		go func() { r, err := service.Upload(ctx, worker, q, b.Bytes()); ch <- outcome{r, err} }()
	}
	var first documents.Result
	for range cap(ch) {
		res := <-ch
		require.NoError(t, res.err)
		if first.ID != "" {
			require.Equal(t, first, res.result)
		}
		first = res.result
	}
	require.EqualValues(t, 2, first.Version)
	check("SELECT count(*)=1 FROM document_versions")
	check("SELECT count(*)=1 FROM project_history")
	check("SELECT count(*)=1 FROM command_receipts WHERE status_code=202")
	changed := q
	changed.Title = "Other"
	_, err = service.Upload(ctx, worker, changed, b.Bytes())
	require.ErrorIs(t, err, access.ErrConflict)
	changed.Key = uuid.NewString()
	_, err = service.Upload(ctx, worker, changed, b.Bytes())
	require.ErrorIs(t, err, access.ErrStale)
	list, version, err := service.List(ctx, worker, q)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, first.Version, version)
	require.Equal(t, "quarantine", list[0].State)
	target := q
	target.DocumentID, target.VersionID = list[0].DocumentID, first.ID
	target.Expected = version
	target.Key = uuid.NewString()
	file, err := service.Download(ctx, worker, target)
	require.ErrorIs(t, err, access.ErrNotFound)
	require.Empty(t, file.Data)
	exec("UPDATE document_versions SET state='ready',scanned_at=now() WHERE id=$1", first.ID)
	replacement := target
	replacement.VersionID = ""
	second, err := service.Upload(ctx, worker, replacement, b.Bytes())
	require.NoError(t, err)
	exec("UPDATE document_versions SET state='rejected',scanned_at=now() WHERE id=$1", second.ID)
	file, err = service.Download(ctx, worker, target)
	require.NoError(t, err)
	require.Equal(t, b.Bytes(), file.Data)
	require.NoError(t, service.Finish(ctx, target, file, false))
	check("SELECT count(*)=1 FROM audit_events WHERE action='document.delivery' AND outcome='interrupted'")
	check("SELECT count(*)=0 FROM audit_events WHERE action='document.delivery' AND outcome='complete'")
	mismatch := target
	mismatch.DocumentID = uuid.NewString()
	_, err = service.Download(ctx, worker, mismatch)
	require.ErrorIs(t, err, access.ErrNotFound)
	// Neither same-length corruption nor missing bytes can leak partial data.
	var opaque string
	require.NoError(t, owner.QueryRow(ctx, "SELECT object_key FROM document_versions WHERE id=$1", first.ID).Scan(&opaque))
	path := filepath.Join(root, "private", opaque)
	require.NotContains(t, opaque, "map.png")
	require.NoError(t, os.WriteFile(path, make([]byte, b.Len()), 0600))
	file, err = service.Download(ctx, worker, target)
	require.Error(t, err)
	require.Empty(t, file.Data)
	require.NoError(t, os.Remove(path))
	file, err = service.Download(ctx, worker, target)
	require.Error(t, err)
	require.Empty(t, file.Data)
	require.NoError(t, os.WriteFile(path, b.Bytes(), 0600))
	// An assignment lost during remote I/O must prevent both disclosure and
	// issuance of another successful authorization audit.
	revoked := service
	revoked.Open = func(context.Context, string) (storage.Store, error) {
		exec("DELETE FROM project_assignments WHERE staff_id=$1", employee)
		return local, nil
	}
	file, err = revoked.Download(ctx, worker, target)
	require.ErrorIs(t, err, access.ErrNotFound)
	require.Empty(t, file.Data)
	check("SELECT count(*)=1 FROM audit_events WHERE action='document.authorize'")
	exec("INSERT INTO project_assignments VALUES($1,$2,$3,'crew')", office, project, employee)
	page, err := service.History(ctx, worker, q, 1, "")
	require.NoError(t, err)
	require.NotEmpty(t, page.NextCursor)
	require.Equal(t, second.ID, page.Versions[0].ID)
	next, err := service.History(ctx, worker, q, 1, page.NextCursor)
	require.NoError(t, err)
	require.Equal(t, first.ID, next.Versions[0].ID)
	require.True(t, next.Versions[0].CurrentReady)
	require.False(t, page.Versions[0].CurrentReady)
	require.Empty(t, next.NextCursor)
	// A scan result does not override later storage reconciliation.
	for _, integrity := range []string{"corrupt", "unavailable", "verified"} {
		exec("UPDATE document_versions SET integrity=$1 WHERE id=$2", integrity, first.ID)
		history, err := service.History(ctx, worker, q, 1, page.NextCursor)
		require.NoError(t, err)
		require.Len(t, history.Versions, 1)
		item := history.Versions[0]
		require.Equal(t, first.ID, item.ID)
		require.Equal(t, integrity == "verified", item.CurrentReady)
		if integrity == "verified" {
			require.Equal(t, "ready", item.State)
		} else {
			require.Equal(t, "unavailable", item.State)
		}
	}
	_, err = service.History(ctx, admin, q, 1, page.NextCursor)
	require.ErrorIs(t, err, access.ErrInvalid)
	// The source can retire after the first lookup but before opening it.
	moved := service
	newBackend := uuid.NewString()
	exec("INSERT INTO storage_backends(id,name,kind,bucket) VALUES($1,'Destination','local','new-private')", newBackend)
	moved.Open = func(_ context.Context, id string) (storage.Store, error) {
		if id == backend {
			exec("UPDATE document_versions SET backend_id=$1 WHERE id=$2", newBackend, first.ID)
			return nil, access.ErrNotFound
		}
		require.Equal(t, newBackend, id)
		return local, nil
	}
	file, err = moved.Download(ctx, worker, target)
	require.NoError(t, err)
	require.Equal(t, b.Bytes(), file.Data)
	target.Expected = second.Version
	_, err = service.Retire(ctx, worker, target)
	require.ErrorIs(t, err, access.ErrForbidden)
	removed, err := service.Retire(ctx, admin, target)
	require.NoError(t, err)
	_, err = service.Download(ctx, worker, target)
	require.ErrorIs(t, err, access.ErrNotFound)
	list, _, err = service.List(ctx, worker, q)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, second.ID, list[0].ID)

	proposal := q
	proposal.Category, proposal.Expected, proposal.Key = "proposal", removed.Version, uuid.NewString()
	evidence, err := service.Upload(ctx, admin, proposal, b.Bytes())
	require.NoError(t, err)
	_, _, err = service.List(ctx, worker, proposal)
	require.ErrorIs(t, err, access.ErrForbidden)
	list, _, err = service.List(ctx, admin, proposal)
	require.NoError(t, err)
	require.Len(t, list, 1)
	proposal.DocumentID, proposal.VersionID, proposal.Expected = list[0].DocumentID, evidence.ID, evidence.Version
	exec("UPDATE document_versions SET state='ready',scanned_at=now() WHERE id=$1", evidence.ID)
	exec("INSERT INTO document_evidence(decision_id,project_id,document_id,version_id) VALUES(gen_random_uuid(),$1,$2,$3)", project, proposal.DocumentID, evidence.ID)
	_, err = service.Retire(ctx, admin, proposal)
	require.ErrorIs(t, err, access.ErrConflict)
	invoice := q
	invoice.Category, invoice.Expected, invoice.Key = "billing", evidence.Version, uuid.NewString()
	_, err = service.Upload(ctx, billing, invoice, b.Bytes())
	require.NoError(t, err)
	_, _, err = service.List(ctx, admin, invoice)
	require.ErrorIs(t, err, access.ErrForbidden)
	workspace := work.Store{Pool: runtime}
	for hash, want := range map[[32]byte]int{admin: 2, worker: 1} {
		detail, err := workspace.Project(ctx, hash, office, project)
		require.NoError(t, err)
		require.Equal(t, want, detail.DocumentVersionCount)
	}
	exec("DELETE FROM project_assignments WHERE staff_id=$1", employee)
	_, _, err = service.List(ctx, worker, q)
	require.ErrorIs(t, err, access.ErrNotFound)
	_, err = service.Upload(ctx, worker, q, b.Bytes())
	require.ErrorIs(t, err, access.ErrNotFound)
}
