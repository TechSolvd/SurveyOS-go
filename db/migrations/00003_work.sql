-- +goose Up
CREATE TABLE company_numbering_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    time_zone text NOT NULL
);

-- +goose StatementBegin
CREATE FUNCTION check_company_zone() RETURNS trigger LANGUAGE plpgsql
SET search_path = pg_catalog, public, pg_temp AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_timezone_names WHERE name = NEW.time_zone) THEN
        RAISE EXCEPTION 'Unknown company time zone' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER validate_company_zone BEFORE INSERT OR UPDATE ON company_numbering_settings
FOR EACH ROW EXECUTE FUNCTION check_company_zone();
INSERT INTO company_numbering_settings (time_zone) VALUES ('America/New_York');

CREATE TABLE annual_job_counters (
    year integer PRIMARY KEY CHECK (year BETWEEN 1 AND 9999),
    last_value integer NOT NULL DEFAULT 0 CHECK (last_value BETWEEN 0 AND 9999)
);

-- A new century cannot silently issue another year's prefix.
CREATE UNIQUE INDEX one_century_per_prefix ON annual_job_counters ((year % 100));

-- Digits are globally reserved even when the current identifier has a prefix.
CREATE TABLE job_allocations (
    digits text PRIMARY KEY CHECK (digits ~ '^[0-9]{6}$' AND right(digits,4) <> '0000'),
    job_number text NOT NULL CHECK (job_number IN (digits, 'P-' || digits)),
    year integer NOT NULL REFERENCES annual_job_counters (year),
    allocated_xid xid8 NOT NULL DEFAULT pg_current_xact_id(),
    CHECK (left(digits, 2)::integer = year % 100)
);
CREATE TRIGGER allocation_history BEFORE UPDATE OR DELETE OR TRUNCATE ON job_allocations
FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();

-- Owner-only clock input for isolated year-boundary tests. Production passes
-- database time through allocate_job_number, independent of the session zone.
-- +goose StatementBegin
CREATE FUNCTION allocate_job_number_at(is_proposal boolean, issued_at timestamptz)
RETURNS text LANGUAGE plpgsql STRICT SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    allocation_year integer;
    sequence_value integer;
    candidate text;
    identifier text;
BEGIN
    SELECT extract(year FROM issued_at AT TIME ZONE time_zone)::integer
        INTO STRICT allocation_year FROM company_numbering_settings FOR SHARE;
    -- Both the year and its two-digit prefix can race on the first insert.
    -- Arbitrate both unique indexes, then lock only this exact year's counter.
    INSERT INTO annual_job_counters (year) VALUES (allocation_year)
        ON CONFLICT DO NOTHING;
    SELECT last_value INTO sequence_value FROM annual_job_counters
        WHERE year = allocation_year FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Job number year prefix already reserved' USING ERRCODE = '23505';
    END IF;

    -- Recheck permanent reservations if a counter was ever restored out of sync.
    WHILE sequence_value < 9999 LOOP
        sequence_value := sequence_value + 1;
        candidate := lpad((allocation_year % 100)::text,2,'0') || lpad(sequence_value::text,4,'0');
        identifier := CASE WHEN is_proposal THEN 'P-' ELSE '' END || candidate;
        INSERT INTO job_allocations (digits,job_number,year) VALUES (candidate,identifier,allocation_year)
            ON CONFLICT (digits) DO NOTHING;
        IF FOUND THEN
            UPDATE annual_job_counters SET last_value = sequence_value WHERE year = allocation_year;
            RETURN identifier;
        END IF;
    END LOOP;
    RAISE EXCEPTION 'Annual job numbers exhausted' USING ERRCODE = '22003';
END;
$$;
-- +goose StatementEnd

CREATE FUNCTION allocate_job_number(is_proposal boolean) RETURNS text
LANGUAGE sql VOLATILE STRICT SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp
RETURN public.allocate_job_number_at(is_proposal, statement_timestamp());

CREATE TABLE clients (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    office_id uuid NOT NULL REFERENCES offices (id),
    kind text NOT NULL CHECK (kind IN ('person','organization')),
    name text NOT NULL CHECK (name ~ '^[^[:space:]](.*[^[:space:]])?$'),
    billing_address text CHECK (billing_address ~ '^[^[:space:]](.*[^[:space:]])?$'),
    archived_at timestamptz CHECK (isfinite(archived_at)),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (office_id,id)
);
CREATE INDEX clients_directory ON clients (office_id,name,id);

CREATE TABLE contacts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    client_id uuid NOT NULL REFERENCES clients (id),
    name text NOT NULL CHECK (name ~ '^[^[:space:]](.*[^[:space:]])?$'),
    email text CHECK (email ~ '^[^[:space:]]+$'),
    phone text CHECK (phone ~ '^[^[:space:]](.*[^[:space:]])?$'),
    is_primary boolean NOT NULL DEFAULT false,
    retired_at timestamptz CHECK (isfinite(retired_at)),
    CHECK (email IS NOT NULL OR phone IS NOT NULL)
);
CREATE INDEX contacts_client ON contacts (client_id);
CREATE UNIQUE INDEX contacts_active_primary ON contacts (client_id)
    WHERE is_primary AND retired_at IS NULL;

CREATE TABLE projects (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    office_id uuid NOT NULL REFERENCES offices (id),
    client_id uuid NOT NULL,
    job_number text NOT NULL UNIQUE CHECK (job_number ~ '^(P-)?[0-9]{6}$'),
    name text NOT NULL CHECK (name ~ '^[^[:space:]](.*[^[:space:]])?$'),
    service text NOT NULL CHECK (service ~ '^[^[:space:]](.*[^[:space:]])?$'),
    site_address text NOT NULL CHECK (site_address ~ '^[^[:space:]](.*[^[:space:]])?$'),
    county text CHECK (county ~ '^[^[:space:]](.*[^[:space:]])?$'),
    stage text NOT NULL DEFAULT 'quote' CHECK (stage IN ('quote','research','field','drafting','review','delivered','complete','cancelled')),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(created_at)),
    stage_entered_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(stage_entered_at)),
    target_date date CHECK (isfinite(target_date)),
    estimated_field_minutes integer CHECK (estimated_field_minutes >= 0),
    estimated_points integer CHECK (estimated_points >= 0),
    collected_points integer CHECK (collected_points >= 0),
    held_at timestamptz CHECK (isfinite(held_at)),
    hold_reason text CHECK (hold_reason ~ '^[^[:space:]](.*[^[:space:]])?$'),
    archived_at timestamptz CHECK (isfinite(archived_at)),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (office_id,id),
    FOREIGN KEY (office_id,client_id) REFERENCES clients (office_id,id),
    CHECK (stage_entered_at >= created_at),
    CHECK ((held_at IS NULL) = (hold_reason IS NULL)),
    CHECK (held_at IS NULL OR stage NOT IN ('complete','cancelled')),
    CHECK (archived_at IS NULL OR stage IN ('complete','cancelled'))
);
CREATE UNIQUE INDEX projects_digits ON projects (right(job_number,6));
CREATE INDEX projects_client ON projects (office_id,client_id,id);
CREATE INDEX projects_stage ON projects (office_id,stage,target_date,id);

CREATE TABLE project_identifiers (
    project_id uuid NOT NULL REFERENCES projects (id),
    job_number text NOT NULL UNIQUE,
    issued_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(issued_at)),
    PRIMARY KEY (project_id,job_number)
);
CREATE TRIGGER identifier_history BEFORE UPDATE OR DELETE OR TRUNCATE ON project_identifiers
FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();

-- +goose StatementBegin
CREATE FUNCTION record_job_number() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NOT EXISTS (
            SELECT FROM job_allocations WHERE digits = right(NEW.job_number,6)
            AND job_number = NEW.job_number AND allocated_xid = pg_current_xact_id()
        ) THEN
            RAISE EXCEPTION 'Project needs a fresh allocation' USING ERRCODE = '23514';
        END IF;
    ELSIF OLD.job_number <> 'P-' || NEW.job_number THEN
        RAISE EXCEPTION 'Only original proposal digits can be retained' USING ERRCODE = '23514';
    END IF;
    INSERT INTO project_identifiers (project_id, job_number) VALUES (NEW.id, NEW.job_number);
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER record_identifier AFTER INSERT OR UPDATE OF job_number ON projects
FOR EACH ROW EXECUTE FUNCTION record_job_number();

-- E5 owns the surrounding acceptance transaction, including the decision,
-- stage, new version, audit and history. This operation only preserves identity.
-- +goose StatementBegin
CREATE FUNCTION convert_proposal_number(project uuid, expected_version bigint) RETURNS text
LANGUAGE plpgsql STRICT SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    assigned text;
BEGIN
    UPDATE projects SET job_number = right(job_number,6)
    WHERE id = project AND version = expected_version AND job_number LIKE 'P-%'
        AND stage = 'quote' AND archived_at IS NULL AND held_at IS NULL
    RETURNING job_number INTO STRICT assigned;
    RETURN assigned;
END;
$$;
-- +goose StatementEnd

CREATE TABLE project_assignments (
    office_id uuid NOT NULL,
    project_id uuid NOT NULL,
    staff_id uuid NOT NULL,
    duty text NOT NULL CHECK (duty IN ('manager','researcher','crew','drafter','checker')),
    PRIMARY KEY (project_id,staff_id,duty),
    FOREIGN KEY (office_id,project_id) REFERENCES projects (office_id,id),
    FOREIGN KEY (office_id,staff_id) REFERENCES memberships (office_id,staff_id)
);
CREATE INDEX assignments_staff ON project_assignments (office_id,staff_id,project_id);

CREATE TABLE project_history (
    project_id uuid NOT NULL REFERENCES projects (id),
    version bigint NOT NULL CHECK (version > 0),
    event_id uuid NOT NULL UNIQUE REFERENCES audit_events (id),
    stage text NOT NULL,
    held boolean NOT NULL,
    archived boolean NOT NULL,
    reason text,
    occurred_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(occurred_at)),
    PRIMARY KEY (project_id,version)
);
CREATE TRIGGER project_history_immutable BEFORE UPDATE OR DELETE OR TRUNCATE ON project_history
FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();

CREATE TABLE tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    office_id uuid NOT NULL,
    project_id uuid NOT NULL,
    title text NOT NULL CHECK (title ~ '^[^[:space:]](.*[^[:space:]])?$'),
    assignee_id uuid,
    due_at timestamptz CHECK (isfinite(due_at)),
    status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','in_progress','done','cancelled')),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    FOREIGN KEY (office_id,project_id) REFERENCES projects (office_id,id),
    FOREIGN KEY (office_id,assignee_id) REFERENCES memberships (office_id,staff_id)
);
CREATE INDEX tasks_assignee ON tasks (office_id,assignee_id,status,due_at,id);
CREATE INDEX tasks_project ON tasks (project_id);

CREATE TABLE recent_projects (
    office_id uuid NOT NULL,
    staff_id uuid NOT NULL,
    project_id uuid NOT NULL,
    viewed_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(viewed_at)),
    PRIMARY KEY (staff_id,project_id),
    FOREIGN KEY (office_id,project_id) REFERENCES projects (office_id,id),
    FOREIGN KEY (office_id,staff_id) REFERENCES memberships (office_id,staff_id)
);
CREATE INDEX recents_staff ON recent_projects (office_id,staff_id,viewed_at DESC,project_id);

-- F01C. Caller already holds the affected office(s) and employee row.
-- For a global disable, process every project in UUID order across offices.
-- +goose StatementBegin
CREATE FUNCTION revoke_work_access(p_staff uuid, p_office uuid, p_actor uuid,
                                   p_request uuid, remove_duties boolean)
RETURNS void LANGUAGE plpgsql SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    work projects%ROWTYPE;
    old_duties text[];
    old_tasks uuid[];
    event uuid;
BEGIN
    -- A coordinator losing only queue access keeps eligible assigned work.
    DELETE FROM recent_projects r
    WHERE r.staff_id = p_staff AND (p_office IS NULL OR r.office_id = p_office)
      AND (remove_duties OR NOT EXISTS (
          SELECT FROM project_assignments a
          WHERE a.project_id = r.project_id AND a.staff_id = p_staff
      ));
    IF NOT remove_duties THEN RETURN; END IF;

    FOR work IN
        SELECT p.* FROM projects p
        WHERE (p_office IS NULL OR p.office_id = p_office)
          AND (EXISTS (SELECT FROM project_assignments a
                       WHERE a.project_id = p.id AND a.staff_id = p_staff)
               OR EXISTS (SELECT FROM tasks t WHERE t.project_id = p.id
                          AND t.assignee_id = p_staff AND t.status IN ('open','in_progress')))
        ORDER BY p.id FOR UPDATE
    LOOP
        WITH removed AS (
            DELETE FROM project_assignments
            WHERE project_id = work.id AND staff_id = p_staff RETURNING duty
        ) SELECT ARRAY(SELECT duty FROM removed ORDER BY duty) INTO old_duties;
        WITH cleared AS (
            UPDATE tasks SET assignee_id = NULL, version = version + 1
            WHERE project_id = work.id AND assignee_id = p_staff
              AND status IN ('open','in_progress') RETURNING id
        ) SELECT ARRAY(SELECT id FROM cleared ORDER BY id) INTO old_tasks;

        UPDATE projects SET version = version + 1 WHERE id = work.id
        RETURNING version INTO STRICT work.version;
        INSERT INTO audit_events(request_id,actor_id,office_id,action,target_kind,
                                 target_id,target_version,outcome,change_facts)
        VALUES (p_request,p_actor,work.office_id,'work.revoke','project',work.id,work.version,
                'success',jsonb_build_object('staff_id',p_staff,'duties',old_duties,'tasks',old_tasks))
        RETURNING id INTO event;
        INSERT INTO project_history(project_id,version,event_id,stage,held,archived,reason)
        VALUES (work.id,work.version,event,work.stage,work.held_at IS NOT NULL,
                work.archived_at IS NOT NULL,'access revoked');
    END LOOP;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION revoke_work_access(uuid,uuid,uuid,uuid,boolean),
    allocate_job_number_at(boolean,timestamptz),
    allocate_job_number(boolean), convert_proposal_number(uuid,bigint),
    record_job_number(), check_company_zone() FROM PUBLIC;

-- +goose Down
DROP FUNCTION revoke_work_access(uuid,uuid,uuid,uuid,boolean);
DROP TABLE recent_projects, tasks, project_history, project_assignments, project_identifiers, projects, contacts, clients;
DROP FUNCTION record_job_number(), convert_proposal_number(uuid,bigint), allocate_job_number(boolean);
DROP FUNCTION allocate_job_number_at(boolean,timestamptz);
DROP TABLE job_allocations, annual_job_counters, company_numbering_settings;
DROP FUNCTION check_company_zone();
