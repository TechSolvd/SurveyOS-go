package documents

import (
	"bytes"
	"context"
	"crypto/sha256"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres/sqlcgen"
)

type File struct {
	Data                  []byte `json:"-"`
	Actor, Filename, MIME string `json:"-"`
	number                int64
}

type ready struct {
	File
	backend, key string
	size         int64
	digest       []byte
}

func (q Query) ready(ctx context.Context, sc scope) (ready, error) {
	var o ready
	o.Actor = sc.actor
	err := sc.tx.QueryRow(ctx, `SELECT v.number,v.filename,v.mime,v.backend_id::text,v.object_key,v.size,v.sha256
  FROM document_versions v JOIN documents d ON d.id=v.document_id
  WHERE d.office_id=$1 AND d.project_id=$2 AND d.category=$3 AND d.id=$4 AND v.id=$5
  AND v.state='ready' AND v.retired_at IS NULL FOR SHARE OF v`,
		q.OfficeID, q.ProjectID, q.Category, q.DocumentID, q.VersionID).Scan(&o.number, &o.Filename, &o.MIME, &o.backend, &o.key, &o.size, &o.digest)
	return o, err
}

func (o ready) verified(data []byte) bool {
	sum := sha256.Sum256(data)
	return int64(len(data)) == o.size && bytes.Equal(o.digest, sum[:])
}

// Download checks access on both sides of remote I/O. A concurrent migration
// can change the backend while the bytes are in flight, never their identity.
func (s *Store) Download(ctx context.Context, hash [32]byte, q Query) (File, error) {
	var o ready
	err := s.scoped(ctx, hash, q, "", func(sc scope) error {
		var err error
		o, err = q.ready(ctx, sc)
		return err
	})
	if err != nil {
		return File{}, err
	}
	var data []byte
	for attempt := 0; ; attempt++ {
		backend, openErr := s.Open(ctx, o.backend)
		if openErr == nil {
			data, err = backend.Get(ctx, o.key, o.size)
			if err == nil && o.verified(data) {
				break
			}
		}
		if attempt > 0 {
			return File{}, errStorage
		}
		// Source retirement may have raced the read. Only retry a verified
		// location change after checking access again.
		previous := o.backend
		err = s.scoped(ctx, hash, q, "", func(sc scope) error {
			current, err := q.ready(ctx, sc)
			if err != nil {
				return err
			}
			if current.backend == previous {
				return errStorage
			}
			o = current
			return nil
		})
		if err != nil {
			return File{}, err
		}
	}
	err = s.scoped(ctx, hash, q, "", func(sc scope) error {
		current, err := q.ready(ctx, sc)
		if err != nil {
			return err
		}
		if current.Actor != o.Actor || current.number != o.number || current.size != o.size || !bytes.Equal(current.digest, o.digest) {
			return access.ErrNotFound
		}
		return q.audit(ctx, sc.tx, o.File, "document.authorize", "success")
	})
	if err != nil {
		return File{}, err
	}
	o.Data = data
	return o.File, nil
}

func (q Query) audit(ctx context.Context, tx sqlcgen.DBTX, f File, action, outcome string) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit_events(request_id,actor_id,office_id,action,target_kind,target_id,target_version,outcome)
 VALUES($1,$2,$3,$4,'document_version',$5,$6,$7)`, q.RequestID, f.Actor, q.OfficeID, action, q.VersionID, f.number, outcome)
	return err
}

// Finish records what the server observed, even if the session is since revoked.
func (s *Store) Finish(ctx context.Context, q Query, f File, complete bool) error {
	outcome := "interrupted"
	if complete {
		outcome = "complete"
	}
	return q.audit(ctx, s.Pool, f, "document.delivery", outcome)
}
