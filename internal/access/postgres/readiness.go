package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Ready checks the runtime permission boundary at startup and on probes.
func Ready(ctx context.Context, pool *pgxpool.Pool) bool {
	var permitted bool
	err := pool.QueryRow(ctx, `SELECT has_table_privilege('audit_events','INSERT')
 AND NOT has_table_privilege('audit_events','UPDATE,DELETE,TRUNCATE')
 AND NOT has_any_column_privilege('external_identities','INSERT,UPDATE')
 AND NOT has_table_privilege('external_identities','DELETE,TRUNCATE')
 AND NOT has_any_column_privilege('audit_events','UPDATE')
 AND NOT has_column_privilege('audit_events','change_facts','SELECT')
 AND has_schema_privilege('public','USAGE')
 AND (SELECT bool_and(has_table_privilege(rel, 'SELECT'))
      FROM unnest(ARRAY['employee_scope','current_employee_scope','sessions','staff','users',
                        'offices','memberships','role_grants','command_receipts']) AS t(rel))
 AND (SELECT bool_and(has_column_privilege('audit_events', col, 'SELECT'))
      FROM unnest(ARRAY['id','office_id','occurred_at','action','outcome']) AS t(col))
 AND has_table_privilege('command_receipts','INSERT')
 AND has_table_privilege('command_receipts','DELETE')
 AND has_table_privilege('role_grants','INSERT')
 AND has_table_privilege('role_grants','DELETE')
 AND has_table_privilege('sessions','INSERT')
 AND has_column_privilege('sessions','last_used_at','UPDATE')
 AND has_column_privilege('sessions','revoked_at','UPDATE')
 AND has_column_privilege('memberships','ended_at','UPDATE')
 AND has_column_privilege('offices','version','UPDATE')
 AND has_column_privilege('staff','version','UPDATE')`).Scan(&permitted)

	return err == nil && permitted
}
