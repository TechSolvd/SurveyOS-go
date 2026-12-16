package vault

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

// apply holds the configuration root lock. State predicates also fence
// independent worker transitions such as completing a job during a pause.
func apply(ctx context.Context, tx pgx.Tx, c Command, id string, p prepared) error {
	update := func(sql string, args ...any) error {
		tag, err := tx.Exec(ctx, sql, args...)
		if err == nil && tag.RowsAffected() != 1 {
			return access.ErrConflict
		}
		return err
	}
	switch c.Action {
	case "create":
		return update(`INSERT INTO storage_backends(id,name,kind,endpoint,region,bucket,path_style,credentials)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, c.Name, c.Kind, c.Endpoint, c.Region, c.Bucket, c.PathStyle, p.encrypted)
	case "rotate":
		return update("UPDATE storage_backends SET credentials=$2,health='healthy' WHERE id=$1 AND kind='s3' AND retired_at IS NULL", id, p.encrypted)
	case "probe":
		return update("UPDATE storage_backends SET health=$2 WHERE id=$1 AND retired_at IS NULL", id, p.health)
	case "enable":
		return update(`UPDATE storage_backends SET enabled=true,is_primary=NOT EXISTS(SELECT FROM storage_backends WHERE is_primary)
 WHERE id=$1 AND NOT enabled AND retired_at IS NULL AND health='healthy'
 AND NOT EXISTS(SELECT FROM storage_jobs WHERE source=$1 AND state<>'complete')`, id)
	case "primary":
		if _, err := tx.Exec(ctx, "UPDATE storage_backends SET is_primary=false WHERE is_primary"); err != nil {
			return err
		}
		return update(`UPDATE storage_backends SET is_primary=true WHERE id=$1 AND enabled AND health='healthy'
 AND NOT EXISTS(SELECT FROM storage_jobs WHERE source=$1 AND state<>'complete')`, id)
	case "disable":
		return update(`UPDATE storage_backends SET enabled=false,is_primary=false WHERE id=$1 AND enabled
 AND (NOT is_primary OR NOT EXISTS(SELECT FROM storage_backends WHERE enabled AND id<>$1))
 AND NOT EXISTS(SELECT FROM storage_jobs WHERE destination=$1 AND state<>'complete')`, id)
	case "retire":
		return update(`UPDATE storage_backends SET retired_at=statement_timestamp(),credentials=NULL WHERE id=$1 AND NOT enabled AND retired_at IS NULL
 AND NOT EXISTS(SELECT FROM document_versions WHERE backend_id=$1)
 AND NOT EXISTS(SELECT FROM document_uploads WHERE backend_id=$1)
 AND NOT EXISTS(SELECT FROM storage_jobs WHERE $1 IN (source,destination) AND state<>'complete')`, id)
	case "migrate":
		if c.Destination == c.ID {
			return access.ErrInvalid
		}
		return update(`INSERT INTO storage_jobs(id,source,destination,total)
 SELECT $1,s.id,d.id,(SELECT count(*) FROM document_versions WHERE backend_id=s.id)
 FROM storage_backends s,storage_backends d WHERE s.id=$2 AND d.id=$3 AND NOT s.is_primary AND s.retired_at IS NULL
 AND d.enabled AND d.health='healthy' AND EXISTS(SELECT FROM document_versions WHERE backend_id=s.id)
 AND NOT EXISTS(SELECT FROM document_uploads WHERE backend_id=s.id)
 AND NOT EXISTS(SELECT FROM storage_jobs WHERE (source IN (s.id,d.id) OR destination IN (s.id,d.id)) AND state<>'complete')`, id, c.ID, c.Destination)
	case "pause":
		return update("UPDATE storage_jobs SET state='paused',attempts=CASE WHEN lease IS NULL THEN attempts ELSE greatest(0,attempts-1) END,lease=NULL WHERE id=$1 AND state='running'", id)
	case "retry", "resume":
		from := "paused"
		if c.Action == "retry" {
			from = "failed"
		}
		return update(`UPDATE storage_jobs SET state='running',due_at=statement_timestamp(),lease=NULL,
 attempts=CASE WHEN state='failed' THEN 0 ELSE attempts END,failure='' WHERE id=$1 AND state=$2`, id, from)
	default:
		return access.ErrInvalid
	}
}
