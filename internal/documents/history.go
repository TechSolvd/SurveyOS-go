package documents

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

type History struct {
	Versions   []Version `json:"versions"`
	Version    int64     `json:"version"`
	NextCursor string    `json:"nextCursor,omitempty"`
}
type position struct {
	At time.Time
	ID string
}

// Sign the last sort key with the high-entropy session digest. Scope and
// page size are authenticated but do not travel in the cursor.
func (q Query) cursor(hash [32]byte, limit int, pos position) string {
	mac := hmac.New(sha256.New, hash[:])
	scope, _ := json.Marshal([]any{"document.history", q.OfficeID, q.ProjectID, q.Category, limit, pos})
	mac.Write(scope)
	raw, _ := json.Marshal(pos)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(raw))
}
func (s *Store) List(ctx context.Context, hash [32]byte, q Query) ([]Version, int64, error) {
	page, err := s.History(ctx, hash, q, 25, "")
	return page.Versions, page.Version, err
}
func (s *Store) History(ctx context.Context, hash [32]byte, q Query, limit int, cursor string) (History, error) {
	var out History
	var pos position
	if limit < 1 || limit > 100 {
		return out, access.ErrInvalid
	}
	if cursor != "" {
		raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
		if err != nil || len(raw) <= 32 || json.Unmarshal(raw[:len(raw)-32], &pos) != nil || !hmac.Equal([]byte(cursor), []byte(q.cursor(hash, limit, pos))) {
			return out, access.ErrInvalid
		}
	}
	err := s.scoped(ctx, hash, q, "", func(sc scope) error {
		out = History{Version: sc.version}
		rows, err := sc.tx.Query(ctx, `SELECT v.id::text,d.id::text,d.title,v.filename,d.category,
 CASE WHEN v.available AND v.integrity IN ('unavailable','corrupt') THEN 'unavailable' ELSE v.state END,
 v.number,v.size,
 v.available AND v.integrity IN ('unchecked','verified')
 AND NOT EXISTS(SELECT FROM document_versions newer WHERE newer.document_id=d.id AND newer.available
                AND newer.integrity IN ('unchecked','verified') AND newer.number>v.number),
 v.retired_at IS NOT NULL,v.created_at
 FROM documents d JOIN document_versions v ON v.document_id=d.id
 WHERE d.office_id=$1 AND d.project_id=$2 AND d.category=$3 AND v.retired_at IS NULL
 AND ($4::text='' OR (v.created_at,v.id)<($5,NULLIF($4::text,'')::uuid))
 ORDER BY v.created_at DESC,v.id DESC LIMIT $6`, q.OfficeID, q.ProjectID, q.Category, pos.ID, pos.At, limit+1)
		if err != nil {
			return err
		}
		out.Versions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Version])
		if err == nil && len(out.Versions) > limit {
			out.Versions = out.Versions[:limit]
			last := out.Versions[limit-1]
			out.NextCursor = q.cursor(hash, limit, position{last.CreatedAt, last.ID})
		}
		return err
	})
	return out, err
}
