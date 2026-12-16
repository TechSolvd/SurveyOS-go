-- Run as schema owner with psql -X -v runtime=... against a fresh, dedicated role.
\set ON_ERROR_STOP on
BEGIN;
GRANT USAGE ON SCHEMA public TO :"runtime";
GRANT SELECT ON employee_scope, current_employee_scope, sessions, staff, users,
    offices, memberships, role_grants, command_receipts TO :"runtime";
GRANT INSERT ON sessions, role_grants, audit_events, command_receipts TO :"runtime";
GRANT SELECT (id, office_id, occurred_at, action, outcome) ON audit_events TO :"runtime";
GRANT UPDATE (version) ON staff TO :"runtime";
GRANT UPDATE (version) ON offices TO :"runtime";
GRANT UPDATE (ended_at) ON memberships TO :"runtime";
GRANT UPDATE (last_used_at, revoked_at) ON sessions TO :"runtime";
GRANT DELETE ON role_grants, command_receipts TO :"runtime";

GRANT SELECT ON clients, contacts, projects, tasks, project_assignments, recent_projects,
    project_history, project_identifiers, leads, followups TO :"runtime";
GRANT INSERT ON clients, contacts, tasks, project_assignments, recent_projects, project_history, followups TO :"runtime";
GRANT INSERT (id,office_id,client_id,lead_id,job_number,name,service,site_address,county,target_date,
              estimated_field_minutes,estimated_points) ON projects TO :"runtime";
GRANT INSERT (id,office_id,original_inquiry,owner_id,prospect_name,company,email,phone,service,
              site_address,county,source,priority,estimated_fee,next_followup_at,notes) ON leads TO :"runtime";
GRANT UPDATE (owner_id,prospect_name,company,email,phone,service,site_address,county,source,priority,
              estimated_fee,next_followup_at,notes,status,archived_at,version) ON leads TO :"runtime";
GRANT UPDATE (name,kind,billing_address,archived_at,version) ON clients TO :"runtime";
GRANT UPDATE (name,email,phone,is_primary,retired_at) ON contacts TO :"runtime";
GRANT UPDATE (version,stage,stage_entered_at) ON projects TO :"runtime";
GRANT UPDATE (title,assignee_id,due_at,status,version) ON tasks TO :"runtime";
GRANT UPDATE (viewed_at) ON recent_projects TO :"runtime";
GRANT DELETE ON project_assignments, recent_projects TO :"runtime";
GRANT EXECUTE ON FUNCTION allocate_job_number(boolean), revoke_work_access(uuid,uuid,uuid,uuid,boolean) TO :"runtime";

GRANT SELECT ON storage_administrators, storage_settings, storage_backends, storage_jobs, storage_orphans,
    documents, document_versions, document_uploads TO :"runtime";
GRANT UPDATE(version) ON storage_settings TO :"runtime";
GRANT INSERT ON storage_backends, storage_jobs, storage_retained, storage_orphans, documents, document_uploads TO :"runtime";
GRANT UPDATE(credentials,health,enabled,is_primary,retired_at) ON storage_backends TO :"runtime";
GRANT UPDATE(state,completed,attempts,failure,lease,due_at) ON storage_jobs TO :"runtime";
GRANT DELETE ON document_uploads TO :"runtime";
GRANT UPDATE(last_number) ON documents TO :"runtime";
GRANT INSERT(document_id,number,filename,mime,backend_id,object_key,sha256,size,created_by) ON document_versions TO :"runtime";
GRANT UPDATE(backend_id,retired_at,check_after,check_lease,integrity) ON document_versions TO :"runtime";
GRANT SELECT ON proposal_revisions, document_evidence TO :"runtime";
GRANT INSERT(project_id,proposal_number,revision,recipient,scope,deliverables,timeline,fee,deposit,
             valid_until,assumptions,exclusions) ON proposal_revisions TO :"runtime";
GRANT INSERT(decision_id,project_id,document_id,version_id) ON document_evidence TO :"runtime";
GRANT UPDATE(status,sent_at,decision_id,decision_maker,decided_at,recorded_by,recorded_at) ON proposal_revisions TO :"runtime";
GRANT EXECUTE ON FUNCTION accept_proposal_number(uuid,bigint) TO :"runtime";
COMMIT;
