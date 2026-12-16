-- +goose Up
CREATE TABLE time_entries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    office_id uuid NOT NULL,
    project_id uuid NOT NULL,
    staff_id uuid NOT NULL,
    activity text NOT NULL CHECK (activity IN ('field','travel','research','drafting','review',
        'administration','client_contact','rework','other')),
    started_at timestamptz NOT NULL CHECK (isfinite(started_at) AND extract(epoch FROM started_at) % 60 = 0),
    ended_at timestamptz NOT NULL CHECK (isfinite(ended_at) AND extract(epoch FROM ended_at) % 60 = 0),
    billable boolean NOT NULL,
    note text,
    recorded_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    voided_at timestamptz CHECK (isfinite(voided_at) AND voided_at >= recorded_at),
    voided_by uuid CHECK (voided_by = staff_id),
    void_reason text CHECK (btrim(void_reason) <> ''),
    replaces_id uuid UNIQUE CHECK (replaces_id <> id),
    CHECK (ended_at > started_at AND ended_at <= recorded_at),
    CHECK (num_nonnulls(voided_at,voided_by,void_reason) IN (0,3)),
    FOREIGN KEY (office_id,project_id) REFERENCES projects(office_id,id),
    FOREIGN KEY (office_id,staff_id) REFERENCES memberships(office_id,staff_id),
    UNIQUE (project_id,staff_id,id),
    FOREIGN KEY (project_id,staff_id,replaces_id) REFERENCES time_entries(project_id,staff_id,id)
);
CREATE INDEX effort_worker_active ON time_entries(staff_id,ended_at,started_at) WHERE voided_at IS NULL;
CREATE INDEX effort_project ON time_entries(project_id,staff_id,started_at DESC,id);
REVOKE ALL ON time_entries FROM PUBLIC;

-- The runtime may only set the void metadata once. Replacements are new rows.
-- +goose StatementBegin
CREATE FUNCTION guard_time_void() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.voided_at IS NOT NULL OR NEW.voided_at IS NULL THEN
        RAISE EXCEPTION 'immutable void' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER time_void BEFORE UPDATE ON time_entries
    FOR EACH ROW EXECUTE FUNCTION guard_time_void();
REVOKE ALL ON FUNCTION guard_time_void() FROM PUBLIC;

-- +goose Down
DROP TABLE time_entries;
DROP FUNCTION guard_time_void();
