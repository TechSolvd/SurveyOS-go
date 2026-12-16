package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/TechSolvd/SurveyOS-go/internal/documents"
	"github.com/TechSolvd/SurveyOS-go/internal/screening"
	"github.com/TechSolvd/SurveyOS-go/internal/vault"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// UseDocuments wires the production services before serving any requests.
func (s *server) UseDocuments(pool *pgxpool.Pool) {
	s.vault = &vault.Service{Pool: pool}
	s.files = &documents.Store{Pool: pool, Open: s.vault.Open}
	s.transfers = make(map[string]int)
}

func (s *server) fileRequest(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := s.current(w, r); !ok {
		return false
	}
	if s.files == nil {
		fail(w, 503)
		return false
	}
	if r.URL.RawQuery != "" {
		fail(w, 400)
		return false
	}
	return true
}
func (s *server) fileWrite(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if !s.fileRequest(w, r) {
		return 0, false
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(csrf(token(r, sessionCookie)))) != 1 {
		fail(w, 403)
		return 0, false
	}
	key := r.Header.Get("Idempotency-Key")
	id, err := uuid.Parse(key)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || id.String() != key || len(r.Header.Values("Idempotency-Key")) != 1 {
		fail(w, 400)
		return 0, false
	}
	v, status := commandVersion(r, "document")
	if status != 0 {
		fail(w, status)
		return 0, false
	}
	return v, true
}
func documentQuery(w http.ResponseWriter, r *http.Request, office, project uuid.UUID, category string) documents.Query {
	return documents.Query{OfficeID: office.String(), ProjectID: project.String(), Category: category, Key: r.Header.Get("Idempotency-Key"), RequestID: w.Header().Get("X-Request-ID")}
}
func (s *server) ListDocuments(w http.ResponseWriter, r *http.Request, office, project uuid.UUID, category string, p ListDocumentsParams) {
	if _, ok := s.current(w, r); !ok {
		return
	}
	if s.files == nil {
		fail(w, 503)
		return
	}
	args, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		fail(w, 400)
		return
	}
	for k, v := range args {
		if (k != "cursor" && k != "limit") || len(v) != 1 {
			fail(w, 400)
			return
		}
	}
	limit := 25
	if p.Limit != nil {
		limit = *p.Limit
	}
	page, err := s.files.History(r.Context(), sessionHash(r), documentQuery(w, r, office, project, category), limit, args.Get("cursor"))
	workResponse(w, 200, page, err)
}

func (s *server) acquireTransfer(w http.ResponseWriter, r *http.Request, q documents.Query) func() {
	actor, err := s.files.TransferActor(r.Context(), sessionHash(r), q)
	if err != nil {
		workResponse(w, 200, nil, err)
		return nil
	}
	release := s.reserveSlot(actor)
	if release == nil {
		w.Header().Set("Retry-After", "1")
		fail(w, 429)
	}
	return release
}
func (s *server) reserveSlot(actor string) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.transfers {
		total += n
	}
	if total >= 4 || s.transfers[actor] >= 2 {
		return nil
	}
	s.transfers[actor]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.transfers[actor]--
		if s.transfers[actor] == 0 {
			delete(s.transfers, actor)
		}
	}
}

func readUpload(r *http.Request, q *documents.Query) ([]byte, int) {
	if len(r.Header.Values("Content-Type")) != 1 {
		return nil, 415
	}
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, 415
	}
	var data []byte
	seen := map[string]bool{}
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var large *http.MaxBytesError
			if errors.As(err, &large) {
				return nil, 413
			}
			return nil, 400
		}
		// Read the original name before multipart.FileName can strip path components.
		kind, p, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		field := p["name"]
		if err != nil || kind != "form-data" || len(part.Header.Values("Content-Disposition")) != 1 || seen[field] || part.Header.Get("Content-Transfer-Encoding") != "" {
			return nil, 400
		}
		seen[field] = true
		limit := int64(800)
		if field == "file" {
			limit = screening.Limit()
		} else if p["filename"] != "" {
			return nil, 400
		}
		b, err := io.ReadAll(io.LimitReader(part, limit+1))
		if int64(len(b)) > limit {
			return nil, 413
		}
		if err != nil {
			return nil, 400
		}
		switch field {
		case "file":
			data = b
			q.Filename = p["filename"]
		case "title":
			q.Title = string(b)
		case "documentId":
			id, err := uuid.Parse(string(b))
			if err != nil || id.String() != string(b) {
				return nil, 400
			}
			q.DocumentID = id.String()
		default:
			return nil, 400
		}
	}
	if !seen["title"] || !seen["file"] || q.Filename == "" {
		return nil, 400
	}
	return data, 0
}

func (s *server) UploadDocument(w http.ResponseWriter, r *http.Request, office, project uuid.UUID, category string, _ UploadDocumentParams) {
	expected, ok := s.fileWrite(w, r)
	if !ok {
		return
	}
	q := documentQuery(w, r, office, project, category)
	release := s.acquireTransfer(w, r, q)
	if release == nil {
		return
	}
	defer release()
	q.Expected = expected
	// Extend the transport deadlines only for authenticated, bounded uploads.
	controller := http.NewResponseController(w)
	if deadline, ok := r.Context().Deadline(); ok {
		for _, err := range []error{controller.SetReadDeadline(deadline.Add(-time.Minute)), controller.SetWriteDeadline(deadline.Add(5 * time.Second))} {
			if err != nil && !errors.Is(err, http.ErrNotSupported) {
				fail(w, 503)
				return
			}
		}
	}
	data, status := readUpload(r, &q)
	if status != 0 {
		fail(w, status)
		return
	}
	result, err := s.files.Upload(r.Context(), sessionHash(r), q, data)
	workResponse(w, 202, map[string]any{"id": result.ID, "version": result.Version, "state": "quarantine"}, err)
}

func (s *server) RetireDocument(w http.ResponseWriter, r *http.Request, office, project uuid.UUID, category string, doc, version uuid.UUID, _ RetireDocumentParams) {
	expected, ok := s.fileWrite(w, r)
	if !ok {
		return
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		fail(w, 400)
		return
	}
	q := documentQuery(w, r, office, project, category)
	q.Expected = expected
	q.DocumentID = doc.String()
	q.VersionID = version.String()
	out, err := s.files.Retire(r.Context(), sessionHash(r), q)
	workResponse(w, 200, out, err)
}
func (s *server) DownloadDocument(w http.ResponseWriter, r *http.Request, office, project uuid.UUID, category string, doc, version uuid.UUID) {
	if !s.fileRequest(w, r) {
		return
	}
	q := documentQuery(w, r, office, project, category)
	release := s.acquireTransfer(w, r, q)
	if release == nil {
		return
	}
	defer release()
	q.DocumentID = doc.String()
	q.VersionID = version.String()
	f, err := s.files.Download(r.Context(), sessionHash(r), q)
	if err != nil {
		workResponse(w, 200, nil, err)
		return
	}
	if deadline, ok := r.Context().Deadline(); ok {
		err = http.NewResponseController(w).SetWriteDeadline(deadline)
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			fail(w, 503)
			s.finishDownload(r, q, f, false)
			return
		}
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Filename}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(f.Data)))
	w.WriteHeader(200)
	n, err := w.Write(f.Data)
	complete := err == nil && n == len(f.Data) && http.NewResponseController(w).Flush() == nil
	s.finishDownload(r, q, f, complete)
}
func (s *server) finishDownload(r *http.Request, q documents.Query, f documents.File, complete bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	if s.files.Finish(ctx, q, f, complete) != nil {
		log.Printf("delivery audit unavailable request_id=%s", q.RequestID)
	}
}
func (s *server) GetStorage(w http.ResponseWriter, r *http.Request) {
	if !s.fileRequest(w, r) {
		return
	}
	out, err := s.vault.Status(r.Context(), sessionHash(r))
	workResponse(w, 200, out, err)
}

func decodeStorage(b []byte) (vault.Command, bool) {
	var c vault.Command
	if !utf8.Valid(b) || json.Unmarshal(b, &c) != nil {
		return c, false
	}
	req, opt := "action id", ""
	switch c.Action {
	case "create":
		req = "action name kind bucket"
		if c.Kind == "s3" {
			req += " endpoint region accessKey secretKey"
			opt = "pathStyle"
		} else if c.Kind != "local" {
			return c, false
		}
	case "rotate":
		req += " accessKey secretKey"
	case "migrate":
		req += " destination"
	case "pause", "resume", "retry", "enable", "disable", "primary", "retire", "probe":
	default:
		return c, false
	}
	if _, err := fields(b, req, opt); err != nil {
		return c, false
	}
	valid := func(id string) bool { u, err := uuid.Parse(id); return err == nil && u.String() == id }
	return c, (c.Action == "create" || valid(c.ID)) && (c.Action != "migrate" || valid(c.Destination))
}
func (s *server) ManageStorage(w http.ResponseWriter, r *http.Request, _ ManageStorageParams) {
	expected, ok := s.fileWrite(w, r)
	if !ok {
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		fail(w, 415)
		return
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			fail(w, 413)
			return
		}
		fail(w, 400)
		return
	}
	c, ok := decodeStorage(b)
	if !ok {
		fail(w, 400)
		return
	}
	if observed, ok := w.(*responseStatus); ok {
		observed.storageAction = c.Action
	}
	out, err := s.vault.Change(r.Context(), sessionHash(r), c, expected, r.Header.Get("Idempotency-Key"), w.Header().Get("X-Request-ID"))
	if errors.Is(err, vault.ErrReplacementProbe) {
		fail(w, 422)
		return
	}
	workResponse(w, 200, out, err)
}
