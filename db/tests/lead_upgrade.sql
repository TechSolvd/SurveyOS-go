-- Disposable database only. Commit E4 data across two separate Goose runs.
\if :seed
BEGIN;
DO $$
BEGIN
    IF to_regclass('public.leads') IS NOT NULL OR EXISTS (
        SELECT FROM information_schema.columns
        WHERE table_schema='public' AND table_name='projects' AND column_name='lead_id'
    ) THEN
        RAISE EXCEPTION 'Expected the pre-lead E4 schema';
    END IF;
END;
$$;

INSERT INTO offices(code,name,time_zone) VALUES ('UPGRADE','Upgrade','UTC') RETURNING id AS office \gset
INSERT INTO users DEFAULT VALUES RETURNING id AS account \gset
INSERT INTO staff(user_id,display_name) VALUES (:'account','Upgrade Test') RETURNING id AS author \gset
INSERT INTO memberships(office_id,staff_id) VALUES (:'office',:'author');
INSERT INTO clients(office_id,kind,name) VALUES (:'office','person','Fixture') RETURNING id AS client \gset
INSERT INTO projects(office_id,client_id,job_number,name,service,site_address)
    VALUES (:'office',:'client',allocate_job_number_at(false,'2026-05-01T12:00:00Z'),'Direct','Survey','Site')
    RETURNING id AS project \gset
INSERT INTO projects(office_id,client_id,job_number,name,service,site_address)
    VALUES (:'office',:'client',allocate_job_number_at(true,'2026-05-01T12:00:00Z'),'Proposal','Survey','Site');
INSERT INTO storage_backends(id,name,kind,bucket,enabled,is_primary)
    VALUES (gen_random_uuid(),'Upgrade','local','upgrade',true,true) RETURNING id AS backend \gset
INSERT INTO documents(office_id,project_id,category,title)
    VALUES (:'office',:'project','operational','Survey') RETURNING id AS document \gset
INSERT INTO document_versions(id,document_id,number,filename,mime,backend_id,object_key,sha256,size,created_by,state,scanned_at)
    VALUES ('00000000-0000-4000-8000-000000000007',:'document',1,'survey.pdf','application/pdf',
            :'backend','upgrade_key',sha256('fixture'::bytea),7,:'author','ready',now());
COMMIT;
\else
DO $$
BEGIN
    IF EXISTS (SELECT FROM leads) OR NOT EXISTS (
        SELECT FROM projects p
        JOIN project_history h ON h.project_id=p.id AND h.version=p.version
        JOIN audit_events a ON a.id=h.event_id AND a.target_id=p.id AND a.target_version=p.version
        JOIN documents d ON (d.office_id,d.project_id)=(p.office_id,p.id)
        JOIN document_versions v ON v.document_id=d.id
        JOIN storage_backends b ON b.id=v.backend_id
        JOIN memberships m ON (m.office_id,m.staff_id)=(p.office_id,v.created_by)
        WHERE p.job_number='260001' AND p.lead_id IS NULL AND p.stage='research' AND p.version=2
          AND h.stage=p.stage AND a.action='project.activate_direct' AND a.actor_id IS NULL
          AND EXISTS (SELECT FROM projects WHERE job_number='P-260002' AND stage='quote' AND version=1)
          AND d.category='operational' AND d.last_number=v.number AND v.number=1
          AND v.id='00000000-0000-4000-8000-000000000007' AND v.available
          AND v.object_key='upgrade_key' AND v.sha256=sha256('fixture'::bytea) AND v.size=7
          AND b.bucket='upgrade' AND b.is_primary
    ) THEN
        RAISE EXCEPTION 'Lead upgrade changed a direct project or its private document';
    END IF;
END;
$$;
\endif
