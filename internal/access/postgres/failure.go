package postgres

import (
	"context"
	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

// Failure runs after the command has rolled back. Never attribute an
// untrusted office or target to a principal outside that scope.
func (s *Store) Failure(ctx context.Context, f access.Failure) error {
	_, err := s.db.Exec(ctx, `WITH actor AS (
 SELECT staff_id, office_id FROM current_employee_scope WHERE token_hash=$1
 ORDER BY (office_id=NULLIF($2::text,'')::uuid) DESC LIMIT 1
 ), scoped AS (
 SELECT staff_id, CASE WHEN office_id=NULLIF($2::text,'')::uuid THEN office_id END AS office_id FROM actor
 )
 INSERT INTO audit_events(request_id,actor_id,office_id,action,target_kind,target_id,outcome,reason_code)
 SELECT $3::text::uuid,s.staff_id,s.office_id,$4,CASE WHEN m.staff_id IS NULL THEN 'request' ELSE 'staff' END,m.staff_id,$5,$6
 FROM (VALUES (1)) dummy(n) LEFT JOIN scoped s ON true
 LEFT JOIN memberships m ON m.office_id=s.office_id AND m.staff_id=NULLIF($7::text,'')::uuid`,
		f.SessionHash[:], f.OfficeID, f.RequestID, f.Action, f.Outcome, f.Reason, f.TargetID)
	return err
}
