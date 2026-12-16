package work

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

// RecordDocumentChange advances the already locked project and captures its
// history in the document command's transaction. A scan changes availability
// independently and never advances the project.
func RecordDocumentChange(ctx context.Context, tx pgx.Tx, office, project, event string, expected int64) error {
	tag, err := tx.Exec(ctx, `WITH changed AS (
 UPDATE projects SET version=version+1 WHERE office_id=$1 AND id=$2 AND version=$3
 RETURNING id,version,stage,held_at,archived_at)
 INSERT INTO project_history(project_id,version,event_id,stage,held,archived)
 SELECT id,version,$4,stage,held_at IS NOT NULL,archived_at IS NOT NULL FROM changed`, office, project, expected, event)
	if err == nil && tag.RowsAffected() != 1 {
		return access.ErrStale
	}
	return err
}
