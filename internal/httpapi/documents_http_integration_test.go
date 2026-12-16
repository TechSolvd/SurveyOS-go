//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access/authtest"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/TechSolvd/SurveyOS-go/internal/vault"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// Simulate transport loss deterministically after the first attachment byte.
type interruptedDownload struct{ *httptest.ResponseRecorder }

func (w interruptedDownload) Write(p []byte) (int, error) {
	n, _ := w.ResponseRecorder.Write(p[:min(len(p), 1)])
	return n, io.ErrClosedPipe
}

type brokenFlush struct{ *httptest.ResponseRecorder }

func (brokenFlush) FlushError() error { return io.ErrClosedPipe }

// Only acknowledge an exact INSTREAM request carrying our quarantined bytes.
func cleanScan(t *testing.T, scanner *vault.Service, data []byte) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "clamd.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)
	defer listener.Close()
	t.Setenv("SURVEYOS_CLAMD_SOCKET", socket)
	expected := binary.BigEndian.AppendUint32([]byte("zINSTREAM\x00"), uint32(len(data)))
	expected = binary.BigEndian.AppendUint32(append(expected, data...), 0)
	done := make(chan error, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		err = c.SetDeadline(time.Now().Add(3 * time.Second))
		request := make([]byte, len(expected))
		if err == nil {
			_, err = io.ReadFull(c, request)
		}
		if err == nil && bytes.Equal(request, expected) {
			_, err = io.WriteString(c, "stream: OK\x00")
		}
		done <- err
	}()
	require.NoError(t, scanner.Scan(t.Context()))
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("scanner did not receive the quarantined bytes")
	}
}

func documentScanner(t *testing.T, owner *pgxpool.Pool) *vault.Service {
	t.Helper()
	ctx := t.Context()
	_, err := owner.Exec(ctx, "CREATE ROLE e4_scanner LOGIN")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := owner.Exec(context.Background(), "DROP OWNED BY e4_scanner; DROP ROLE e4_scanner")
		require.NoError(t, err)
	})
	binary, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, "psql", "-X", "-v", "ON_ERROR_STOP=1", "-v", "scanner=e4_scanner", "-U", "postgres", "-d", "e1_http", "-f", filepath.Join(filepath.Dir(binary), "scanner.sql"))
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql sslmode=disable dbname=e1_http user=e4_scanner")
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	for _, sql := range []string{"SELECT filename FROM document_versions", "SELECT token_hash FROM sessions", "UPDATE document_versions SET backend_id=gen_random_uuid() WHERE false"} {
		_, err := pool.Exec(ctx, sql)
		require.ErrorContains(t, err, "permission denied")
	}
	return &vault.Service{Pool: pool}
}

func TestDocumentHTTP(t *testing.T) {
	ctx := t.Context()
	owner, pool := runtimeDatabase(t)
	staff := runtimeFixtures(t, owner)("Office coordinator", "coordinator")
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := owner.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	check := func(sql string) {
		t.Helper()
		var ok bool
		require.NoError(t, owner.QueryRow(ctx, sql).Scan(&ok))
		require.True(t, ok, sql)
	}
	raw := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	hash := sha256.Sum256([]byte(raw))
	exec(`INSERT INTO sessions(token_hash,identity_id,staff_id,staff_version,created_at,last_used_at,expires_at)
 SELECT $1,identity_id,staff_id,staff_version,now(),now(),now()+interval '1 hour' FROM employee_scope WHERE staff_id=$2`, hash[:], staff)
	project := uuid.NewString()
	exec("INSERT INTO storage_backends(id,name,kind,bucket,enabled,is_primary) VALUES(gen_random_uuid(),'Test','local','private',true,true)")
	exec(`WITH client AS (INSERT INTO clients(office_id,kind,name,billing_address) VALUES($1,'person','Test','Example') RETURNING id)
 INSERT INTO projects(id,office_id,client_id,job_number,name,service,site_address)
 SELECT $2,$1,id,allocate_job_number(false),'Site','Test','Example' FROM client`, office, project)
	t.Setenv("SURVEYOS_STORAGE_ROOT", t.TempDir())
	sessions, store := postgres.NewSessions(pool), postgres.New(pool)
	h, err := New(origin, authtest.Provider{}, sessions, sessions, store, store, &work.Store{Pool: pool})
	require.NoError(t, err)
	h.UseDocuments(pool)

	path := "/api/v1/offices/" + office + "/projects/" + project + "/documents/operational"
	const filename = "privé map.png"
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	t.Setenv("SURVEYOS_UPLOAD_MAX_BYTES", strconv.Itoa(data.Len()))
	request := func(method, url string, body io.Reader) *http.Request {
		r := httptest.NewRequest(method, url, body)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: raw})
		if method == "POST" {
			r.Header.Set("Origin", origin)
			r.Header.Set("X-CSRF-Token", csrf(raw))
			r.Header.Set("Idempotency-Key", uuid.NewString())
			r.Header.Set("If-Match", `"1"`)
		}
		return r
	}
	upload := func(name string, file []byte, extra string) *http.Request {
		t.Helper()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		require.NoError(t, writer.WriteField("title", "Test map"))
		if extra != "" {
			require.NoError(t, writer.WriteField(extra, "again"))
		}
		part, err := writer.CreateFormFile("file", name)
		require.NoError(t, err)
		_, err = part.Write(file)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		r := request("POST", path, &body)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		return r
	}
	send := func(r *http.Request, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, r.URL.Path, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		if status >= 400 {
			require.Empty(t, w.Header().Get("Content-Disposition"))
			require.NotContains(t, w.Body.String(), filename)
			require.False(t, bytes.Contains(w.Body.Bytes(), data.Bytes()))
		}
		return w
	}
	send(request("GET", "/api/v1/storage", nil), 403)
	denied := request("POST", "/api/v1/storage", bytes.NewBufferString(`{"action":"rotate","id":"9a8ef9b0-3a9d-48aa-bfc0-248ba61b76a2","accessKey":"synthetic","secretKey":"rotation-canary"}`))
	denied.Header.Set("Content-Type", "application/json")
	t.Setenv("SURVEYOS_STORAGE_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	send(denied, 403)
	large := request("POST", "/api/v1/storage", bytes.NewReader(make([]byte, 65537)))
	large.ContentLength = -1
	large.TransferEncoding = []string{"chunked"}
	large.Header.Set("Content-Type", "application/json")
	send(large, 413)
	check("SELECT count(*)=1 FROM audit_events a WHERE action='storage.rotate' AND outcome='denied' AND row_to_json(a)::text NOT LIKE '%rotation-canary%'")
	// A rejected credential probe definitely precedes commit. The browser
	// can correct the draft without retrying an ambiguous write.
	exec("INSERT INTO storage_administrators VALUES ($1)", staff)
	exec("INSERT INTO role_grants VALUES ($1,$2,'administrator')", office, staff)
	h.vault.Adapter = func(storage.Config) (storage.Store, error) { return rotationStore{generation: "denied"}, nil }
	create := request("POST", "/api/v1/storage", bytes.NewBufferString(`{"action":"create","kind":"s3","name":"Test","bucket":"office","region":"auto","endpoint":"https://test.invalid","accessKey":"id","secretKey":"initial-canary"}`))
	create.Header.Set("Content-Type", "application/json")
	var created DocumentResult
	require.NoError(t, json.Unmarshal(send(create, 200).Body.Bytes(), &created))
	attempt := request("POST", "/api/v1/storage", bytes.NewBufferString(`{"action":"rotate","id":"`+created.Id+`","accessKey":"bad","secretKey":"rotation-canary"}`))
	attempt.Header.Set("If-Match", `"2"`)
	attempt.Header.Set("Content-Type", "application/json")
	require.NotContains(t, send(attempt, 422).Body.String(), "canary")
	require.NotContains(t, send(request("GET", "/api/v1/storage", nil), 200).Body.String(), "canary")
	check("SELECT count(*)=1 FROM audit_events a WHERE action='storage.rotate' AND outcome='failed' AND row_to_json(a)::text NOT LIKE '%rotation-canary%'")
	exec("DELETE FROM storage_administrators")
	send(request("GET", "/api/v1/storage", nil), 403)
	h.vault.Adapter = nil
	valid := func() *http.Request { return upload(filename, data.Bytes(), "") }
	r := valid()
	r.Header.Del("Cookie")
	send(r, 401)
	r = valid()
	r.Header.Del("X-CSRF-Token")
	send(r, 403)
	r = valid()
	r.Header.Set("Origin", "https://other.invalid")
	send(r, 403)
	r = valid()
	r.Header.Del("If-Match")
	send(r, 428)
	send(upload(filename, data.Bytes(), "title"), 400)
	send(upload(filename, data.Bytes(), "extra"), 400)
	send(upload(filename, []byte("bad"), ""), 422)
	send(upload("../"+filename, data.Bytes(), ""), 422)
	send(upload("map.jpg", data.Bytes(), ""), 422)
	send(upload(filename, nil, ""), 422)
	r = valid()
	r.Header.Add("Idempotency-Key", uuid.NewString())
	send(r, 400)
	r = valid()
	r.Header.Set("X-CSRF-Token", "wrong")
	send(r, 403)
	send(upload(filename, make([]byte, data.Len()+1), ""), 413)
	r = valid()
	r.Body = io.NopCloser(io.LimitReader(r.Body, r.ContentLength-12))
	send(r, 400)
	check("SELECT count(*)=0 FROM document_uploads")
	check("SELECT count(*)=0 FROM document_versions")
	r = valid()
	var result DocumentResult
	require.NoError(t, json.Unmarshal(send(r, 202).Body.Bytes(), &result))
	require.EqualValues(t, 2, result.Version)
	replay := valid()
	replay.Header.Set("Idempotency-Key", r.Header.Get("Idempotency-Key"))
	var retried DocumentResult
	require.NoError(t, json.Unmarshal(send(replay, 202).Body.Bytes(), &retried))
	require.Equal(t, result, retried)
	send(valid(), 412)
	var history DocumentHistory
	require.NoError(t, json.Unmarshal(send(request("GET", path, nil), 200).Body.Bytes(), &history))
	require.Len(t, history.Versions, 1)
	version := history.Versions[0]
	require.Equal(t, result.Id, version.Id)
	require.Equal(t, filename, version.Filename)
	require.Equal(t, "quarantine", version.State)
	content := path + "/" + version.DocumentId + "/" + version.Id
	get := func() *http.Request { return request("GET", content, nil) }
	send(get(), 404)
	scanner := documentScanner(t, owner)
	_, err = pool.Exec(ctx, "UPDATE document_versions SET state='ready',scanned_at=now() WHERE false")
	require.ErrorContains(t, err, "permission denied")
	t.Setenv("SURVEYOS_CLAMD_SOCKET", "")
	require.NoError(t, scanner.Scan(ctx))
	check("SELECT state='quarantine' AND scanned_at IS NULL FROM document_versions")
	check("SELECT count(*)=1 FROM audit_events WHERE action='document.scan' AND outcome='failed'")
	send(get(), 404)
	exec("UPDATE document_versions SET scan_after=now()")
	cleanScan(t, scanner, data.Bytes())
	check("SELECT state='ready' AND scanned_at IS NOT NULL FROM document_versions")
	r = get()
	r.Header.Del("Cookie")
	send(r, 401)
	send(request("GET", path+"/"+uuid.NewString()+"/"+version.Id, nil), 404)
	h.ServeHTTP(interruptedDownload{httptest.NewRecorder()}, get())
	check("SELECT count(*)=1 FROM audit_events WHERE action='document.delivery' AND outcome='interrupted'")
	check("SELECT count(*)=0 FROM audit_events WHERE action='document.delivery' AND outcome='complete'")
	w := send(get(), 200)
	require.Equal(t, data.Bytes(), w.Body.Bytes())
	kind, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	require.NoError(t, err)
	require.Equal(t, "attachment", kind)
	require.Equal(t, filename, params["filename"])
	require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "application/octet-stream", w.Header().Get("Content-Type"))
	check("SELECT count(*)=1 FROM audit_events WHERE action='document.delivery' AND outcome='complete'")
	check("SELECT count(*)=2 FROM audit_events WHERE action='document.authorize' AND outcome='success'")
	exec("ALTER TABLE audit_events ADD CONSTRAINT fail_auth CHECK(action<>'document.authorize') NOT VALID")
	send(get(), 503)
	exec("ALTER TABLE audit_events DROP CONSTRAINT fail_auth")
	h.ServeHTTP(brokenFlush{httptest.NewRecorder()}, get())
	check("SELECT count(*)=2 FROM audit_events WHERE action='document.delivery' AND outcome='interrupted'")
	check("SELECT count(*)=1 FROM audit_events WHERE action='document.delivery' AND outcome='complete'")
	r = request("POST", content+"/retire", nil)
	r.Header.Set("If-Match", `"2"`)
	send(r, 200)
	send(get(), 404)
	require.NoError(t, json.Unmarshal(send(request("GET", path, nil), 200).Body.Bytes(), &history))
	require.Empty(t, history.Versions)
}
