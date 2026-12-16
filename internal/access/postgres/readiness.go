package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Ready checks the runtime permission boundary at startup and on probes.
func Ready(ctx context.Context, pool *pgxpool.Pool) bool {
	var permitted bool
	err := pool.QueryRow(ctx, `SELECT has_table_privilege('audit_events','INSERT')
 AND has_table_privilege('storage_administrators','SELECT')
 AND NOT has_any_column_privilege('storage_administrators','INSERT,UPDATE')
 AND NOT has_table_privilege('storage_administrators','INSERT,UPDATE,DELETE,TRUNCATE')
 AND has_column_privilege('document_versions','backend_id','UPDATE')
 AND NOT has_column_privilege('document_versions','state','INSERT,UPDATE')
 AND NOT has_column_privilege('document_versions','scanned_at','INSERT,UPDATE')
 AND NOT has_table_privilege('document_versions','DELETE,TRUNCATE')
 AND has_table_privilege('storage_jobs','INSERT')
 AND has_table_privilege('storage_orphans','INSERT')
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
 AND has_column_privilege('staff','version','UPDATE')
 AND has_function_privilege('allocate_job_number(boolean)', 'EXECUTE')
 AND has_function_privilege('revoke_work_access(uuid,uuid,uuid,uuid,boolean)', 'EXECUTE')
 AND NOT has_function_privilege('allocate_job_number_at(boolean,timestamptz)', 'EXECUTE')
 AND NOT has_function_privilege('convert_proposal_number(uuid,bigint)', 'EXECUTE')
 AND NOT has_column_privilege('projects','job_number','UPDATE')
 AND NOT has_column_privilege('projects','lead_id','UPDATE')
 AND NOT has_table_privilege('leads','DELETE,TRUNCATE')
 AND NOT has_table_privilege('followups','DELETE,TRUNCATE')
 AND NOT has_any_column_privilege('followups','UPDATE')
 AND NOT has_column_privilege('leads','created_at','INSERT,UPDATE')
 AND (SELECT bool_and(has_column_privilege('leads', col, 'INSERT')
                      AND NOT has_column_privilege('leads', col, 'UPDATE'))
      FROM unnest(ARRAY['id','office_id','original_inquiry']) AS t(col))
 AND (SELECT bool_and(has_column_privilege('leads', col, 'UPDATE')
                      AND NOT has_column_privilege('leads', col, 'INSERT'))
      FROM unnest(ARRAY['status','archived_at','version']) AS t(col))
 AND (SELECT bool_and(has_column_privilege('leads', col, 'INSERT')
                      AND has_column_privilege('leads', col, 'UPDATE'))
      FROM unnest(ARRAY['owner_id','prospect_name','company','email','phone','service','site_address',
                        'county','source','priority','estimated_fee','next_followup_at','notes']) AS t(col))
 AND NOT has_table_privilege('projects','DELETE,TRUNCATE')
 AND NOT has_column_privilege('projects','stage','INSERT')
 AND has_column_privilege('projects','stage','UPDATE')
 AND has_column_privilege('projects','stage_entered_at','UPDATE')
 AND has_function_privilege('accept_proposal_number(uuid,bigint)', 'EXECUTE')
 AND has_table_privilege('proposal_revisions','SELECT')
 AND has_table_privilege('document_evidence','SELECT')
 AND NOT has_table_privilege('proposal_revisions','DELETE,TRUNCATE')
 AND NOT has_table_privilege('document_evidence','DELETE,TRUNCATE')
 AND NOT has_any_column_privilege('document_evidence','UPDATE')
 AND (SELECT bool_and(has_column_privilege('proposal_revisions', col, 'INSERT')
                      AND NOT has_column_privilege('proposal_revisions', col, 'UPDATE'))
      FROM unnest(ARRAY['project_id','proposal_number','revision','recipient','scope','deliverables',
                        'timeline','fee','deposit','valid_until','assumptions','exclusions']) AS t(col))
 AND (SELECT bool_and(has_column_privilege('proposal_revisions', col, 'UPDATE')
                      AND NOT has_column_privilege('proposal_revisions', col, 'INSERT'))
      FROM unnest(ARRAY['status','sent_at','decision_id','decision_maker','decided_at','recorded_by','recorded_at']) AS t(col))
 AND (SELECT bool_and(has_column_privilege('document_evidence', col, 'INSERT'))
      FROM unnest(ARRAY['decision_id','project_id','document_id','version_id']) AS t(col))
 AND (SELECT bool_and(NOT has_any_column_privilege(rel, 'INSERT,UPDATE')
                      AND NOT has_table_privilege(rel, 'DELETE,TRUNCATE'))
      FROM unnest(ARRAY['company_numbering_settings','annual_job_counters',
                        'job_allocations','project_identifiers']) AS t(rel))
 AND (SELECT bool_and(has_table_privilege(rel, 'SELECT'))
      FROM unnest(ARRAY['clients','contacts','projects','tasks','project_assignments',
                        'recent_projects','project_history','project_identifiers','leads','followups']) AS t(rel))
 AND (SELECT bool_and(has_table_privilege(rel, 'INSERT'))
      FROM unnest(ARRAY['clients','contacts','tasks','project_assignments',
                        'recent_projects','project_history','followups']) AS t(rel))
 AND (SELECT bool_and(has_column_privilege('projects', col, 'INSERT'))
      FROM unnest(ARRAY['id','office_id','client_id','lead_id','job_number','name','service','site_address',
                        'county','target_date','estimated_field_minutes','estimated_points']) AS t(col))
 AND (SELECT bool_and(has_column_privilege(rel, col, 'UPDATE')) FROM (VALUES
        ('clients','name'), ('clients','kind'), ('clients','billing_address'),
        ('clients','archived_at'), ('clients','version'), ('contacts','name'),
        ('contacts','email'), ('contacts','phone'), ('contacts','is_primary'),
        ('contacts','retired_at'), ('projects','version'), ('tasks','title'),
        ('tasks','assignee_id'), ('tasks','due_at'), ('tasks','status'),
        ('tasks','version'), ('recent_projects','viewed_at')) AS t(rel,col))
 AND has_table_privilege('project_assignments','DELETE')
 AND has_table_privilege('recent_projects','DELETE')
 AND NOT has_any_column_privilege('project_history','UPDATE')
 AND NOT has_table_privilege('project_history','DELETE,TRUNCATE')`).Scan(&permitted)

	return err == nil && permitted
}
