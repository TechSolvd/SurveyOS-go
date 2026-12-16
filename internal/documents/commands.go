package documents

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/screening"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	upload = "document.upload"
	retire = "document.retire"
)

var errStorage = errors.New("private storage unavailable")

func validTitle(s string) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 200 && strings.TrimSpace(s) == s && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func (q Query) digest(checksum [32]byte) [32]byte {
	q.Key, q.RequestID = "", ""
	b, _ := json.Marshal(q)
	return sha256.Sum256(append(b, checksum[:]...))
}

type command struct {
	Query
	action string
	hash   [32]byte
}

func (c command) check(ctx context.Context, sc scope) (Result, error) {
	var result Result
	args := []any{sc.actor, c.action, c.Key}
	if _, err := sc.tx.Exec(ctx, `DELETE FROM command_receipts WHERE staff_id=$1 AND operation=$2
 AND request_key=$3 AND expires_at<=statement_timestamp()`, args...); err != nil {
		return Result{}, err
	}
	var digest []byte
	err := sc.tx.QueryRow(ctx, `SELECT request_hash,resource_id::text,result_version FROM command_receipts
 WHERE staff_id=$1 AND operation=$2 AND request_key=$3`, args...).Scan(&digest, &result.ID, &result.Version)
	if err == nil {
		if !bytes.Equal(digest, c.hash[:]) {
			return Result{}, access.ErrConflict
		}
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Result{}, err
	}
	if sc.version != c.Expected {
		return Result{}, access.ErrStale
	}
	if sc.closed && c.Category != "billing" {
		return Result{}, access.ErrConflict
	}
	if c.DocumentID != "" {
		var title string
		err = sc.tx.QueryRow(ctx, `SELECT title FROM documents WHERE office_id=$1 AND project_id=$2 AND category=$3 AND id=$4 FOR UPDATE`,
			c.OfficeID, c.ProjectID, c.Category, c.DocumentID).Scan(&title)
		if err != nil {
			return Result{}, err
		}
		if c.action == upload && c.Title != title {
			return Result{}, access.ErrInvalid
		}
	}
	return Result{}, nil
}

func (c command) record(ctx context.Context, sc scope, id string) (Result, error) {
	var event string
	result := Result{ID: id, Version: sc.version + 1}
	err := sc.tx.QueryRow(ctx, `INSERT INTO audit_events(request_id,actor_id,office_id,action,target_kind,target_id,target_version,outcome,change_facts)
 VALUES($1,$2,$3,$4,'project',$5,$6,'success',jsonb_build_object('versionId',$7::text)) RETURNING id::text`, c.RequestID, sc.actor, c.OfficeID, c.action, c.ProjectID, result.Version, id).Scan(&event)
	if err != nil {
		return Result{}, err
	}
	if err = work.RecordDocumentChange(ctx, sc.tx, c.OfficeID, c.ProjectID, event, sc.version); err != nil {
		return Result{}, err
	}
	status := 200
	if c.action == upload {
		status = 202
	}
	_, err = sc.tx.Exec(ctx, `INSERT INTO command_receipts(staff_id,operation,request_key,request_hash,resource_id,result_version,status_code)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, sc.actor, c.action, c.Key, c.hash[:], id, result.Version, status)
	return result, err
}

func (s *Store) run(ctx context.Context, hash [32]byte, c command, apply func(scope) (Result, error)) (Result, error) {
	key, err := uuid.Parse(c.Key)
	if err != nil || key.Version() != 4 || key.Variant() != uuid.RFC4122 || key.String() != c.Key || c.Expected <= 0 {
		return Result{}, access.ErrInvalid
	}
	var result Result
	err = s.scoped(ctx, hash, c.Query, c.action, func(sc scope) error {
		prior, err := c.check(ctx, sc)
		if err != nil {
			return err
		}
		if prior.ID != "" {
			result = prior
			return nil
		}
		result, err = apply(sc)
		return err
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

type staged struct {
	backend, key, mime string
	checksum           [32]byte
	size               int64
}

func (o *staged) reserve(ctx context.Context, sc scope) (Result, error) {
	err := sc.tx.QueryRow(ctx, "SELECT id::text FROM storage_backends WHERE enabled AND is_primary FOR SHARE").Scan(&o.backend)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, errStorage
	}
	if err != nil {
		return Result{}, err
	}
	_, err = sc.tx.Exec(ctx, "INSERT INTO document_uploads(backend_id,object_key) VALUES ($1,$2)", o.backend, o.key)
	return Result{}, err
}

func (o staged) publish(ctx context.Context, sc scope, c command) (Result, error) {
	tag, err := sc.tx.Exec(ctx, "DELETE FROM document_uploads WHERE backend_id=$1 AND object_key=$2", o.backend, o.key)
	if err != nil {
		return Result{}, err
	}
	if tag.RowsAffected() != 1 {
		return Result{}, errStorage
	}
	id := c.DocumentID
	var number int64
	if id == "" {
		err = sc.tx.QueryRow(ctx, `INSERT INTO documents(office_id,project_id,category,title)
   VALUES($1,$2,$3,$4) RETURNING id::text,last_number`, c.OfficeID, c.ProjectID, c.Category, c.Title).Scan(&id, &number)
	} else {
		err = sc.tx.QueryRow(ctx, "UPDATE documents SET last_number=last_number+1 WHERE id=$1 RETURNING last_number", id).Scan(&number)
	}
	if err != nil {
		return Result{}, err
	}
	var versionID string
	err = sc.tx.QueryRow(ctx, `INSERT INTO document_versions(document_id,number,filename,mime,backend_id,object_key,sha256,size,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id::text`, id, number, c.Filename, o.mime, o.backend, o.key, o.checksum[:], o.size, sc.actor).Scan(&versionID)
	if err != nil {
		return Result{}, err
	}
	return c.record(ctx, sc, versionID)
}

// Upload reserves an exclusive key, releases all locks during remote I/O,
// then rechecks the complete command before binding that exact object. Even
// duplicate concurrent puts have distinct, durably tracked reservations.
func (s *Store) Upload(ctx context.Context, hash [32]byte, q Query, data []byte) (Result, error) {
	if !validTitle(q.Title) || q.VersionID != "" {
		return Result{}, access.ErrInvalid
	}
	mime, err := screening.Validate(q.Filename, data)
	if err != nil {
		return Result{}, access.ErrInvalid
	}
	o := staged{key: rand.Text(), mime: mime, size: int64(len(data)), checksum: sha256.Sum256(data)}
	c := command{q, upload, q.digest(o.checksum)}
	prior, err := s.run(ctx, hash, c, func(sc scope) (Result, error) { return o.reserve(ctx, sc) })
	if err != nil || prior.ID != "" {
		return prior, err
	}
	backend, err := s.Open(ctx, o.backend)
	if err != nil || backend.Put(ctx, o.key, data) != nil {
		return Result{}, errStorage
	}
	return s.run(ctx, hash, c, func(sc scope) (Result, error) { return o.publish(ctx, sc, c) })
}

func (s *Store) Retire(ctx context.Context, hash [32]byte, q Query) (Result, error) {
	if q.DocumentID == "" || q.VersionID == "" {
		return Result{}, access.ErrInvalid
	}
	c := command{q, retire, q.digest([32]byte{})}
	return s.run(ctx, hash, c, func(sc scope) (Result, error) {
		tag, err := sc.tx.Exec(ctx, `UPDATE document_versions SET retired_at=statement_timestamp()
  WHERE document_id=$1 AND id=$2 AND retired_at IS NULL`, q.DocumentID, q.VersionID)
		if err != nil {
			return Result{}, err
		}
		if tag.RowsAffected() != 1 {
			return Result{}, access.ErrNotFound
		}
		return c.record(ctx, sc, q.VersionID)
	})
}
