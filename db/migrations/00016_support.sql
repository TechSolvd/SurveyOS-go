-- +goose Up
CREATE TABLE issues (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    office_id uuid NOT NULL,
    project_id uuid,
    reported_by uuid NOT NULL,
    reported_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(reported_at)),
    assignee_id uuid,
    module text NOT NULL CHECK (btrim(module) <> ''),
    kind text NOT NULL CONSTRAINT issue_kind CHECK (kind IN ('bug','data','question','feature')),
    priority text NOT NULL CONSTRAINT issue_priority CHECK (priority IN ('urgent','high','normal','low')),
    status text NOT NULL DEFAULT 'open' CONSTRAINT issue_status CHECK (status IN ('open','in_progress','resolved','closed')),
    title text NOT NULL CHECK (btrim(title) <> ''),
    description text NOT NULL CHECK (btrim(description) <> ''),
    reproduction text,
    expected text,
    actual text,
    resolution text CHECK (btrim(resolution) <> ''),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    FOREIGN KEY (office_id,project_id) REFERENCES projects(office_id,id),
    FOREIGN KEY (office_id,reported_by) REFERENCES memberships(office_id,staff_id),
    FOREIGN KEY (office_id,assignee_id) REFERENCES memberships(office_id,staff_id),
    CONSTRAINT issue_owner CHECK (status='open' OR assignee_id IS NOT NULL),
    CONSTRAINT issue_explanation CHECK ((status IN ('resolved','closed'))=(resolution IS NOT NULL))
);
CREATE INDEX issue_queue ON issues(office_id,status,priority,id);
CREATE INDEX issue_project ON issues(project_id);
CREATE INDEX issue_reporter ON issues(office_id,reported_by,id);

-- A scoped projection of triage history, separate from audit inspection.
CREATE TABLE issue_changes (
    issue_id uuid NOT NULL REFERENCES issues(id),
    version bigint NOT NULL CHECK (version>0),
    event_id uuid NOT NULL UNIQUE REFERENCES audit_events(id),
    changed_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(changed_at)),
    status text NOT NULL CHECK (status IN ('open','in_progress','resolved','closed')),
    assignee_id uuid REFERENCES staff(id),
    resolution text,
    PRIMARY KEY(issue_id,version)
);
CREATE TRIGGER immutable_issue_history BEFORE UPDATE OR DELETE OR TRUNCATE ON issue_changes
FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();
REVOKE ALL ON issues,issue_changes FROM PUBLIC;

-- +goose Down
DROP TABLE issue_changes,issues;
