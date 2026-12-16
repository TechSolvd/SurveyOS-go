-- +goose Up
CREATE TABLE schedule_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id),
    title text NOT NULL CHECK (btrim(title) <> ''),
    kind text NOT NULL CHECK (kind IN ('field','research','drafting','review','meeting','delivery','travel','other')),
    status text NOT NULL DEFAULT 'planned' CHECK (status IN ('planned','confirmed','completed','cancelled')),
    starts_at timestamptz NOT NULL CHECK (isfinite(starts_at)),
    ends_at timestamptz NOT NULL CHECK (isfinite(ends_at) AND ends_at > starts_at),
    all_day boolean NOT NULL,
    location text,
    notes text,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (project_id,id)
);
CREATE INDEX schedule_project ON schedule_events(project_id,starts_at,id);
CREATE INDEX schedule_start ON schedule_events(starts_at,id);

CREATE TABLE event_assignments (
    event_id uuid NOT NULL REFERENCES schedule_events(id),
    staff_id uuid NOT NULL REFERENCES staff(id),
    PRIMARY KEY (event_id,staff_id)
);
CREATE INDEX schedule_staff ON event_assignments(staff_id,event_id);

-- An immutable revision shares the project's audit reference. The runtime
-- never needs to read or write these private snapshots directly.
CREATE TABLE event_history (
    event_id uuid NOT NULL,
    version bigint NOT NULL,
    project_id uuid NOT NULL,
    project_version bigint NOT NULL,
    title text NOT NULL,
    kind text NOT NULL,
    status text NOT NULL,
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    all_day boolean NOT NULL,
    location text,
    notes text,
    staff_ids uuid[] NOT NULL,
    removed_staff_ids uuid[] NOT NULL,
    PRIMARY KEY (event_id,version),
    FOREIGN KEY (project_id,event_id) REFERENCES schedule_events(project_id,id),
    FOREIGN KEY (project_id,project_version) REFERENCES project_history(project_id,version)
);
CREATE INDEX schedule_history ON event_history(project_id,project_version);
CREATE TRIGGER immutable_event_history BEFORE UPDATE OR DELETE OR TRUNCATE ON event_history
FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();

-- Duty replacement temporarily removes every assignment. Reconcile only
-- after its final set is known. This also covers the shared office/global
-- revocation function, preserving its single project version and audit.
-- +goose StatementBegin
CREATE FUNCTION record_schedule_changes() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    operation text;
BEGIN
    SELECT action INTO STRICT operation FROM audit_events WHERE id=NEW.event_id;
    IF operation IN ('project.assign','work.revoke') THEN
        WITH lost AS (
            DELETE FROM event_assignments a USING schedule_events e
            WHERE a.event_id=e.id AND e.project_id=NEW.project_id AND e.status IN ('planned','confirmed')
              AND NOT EXISTS (SELECT FROM project_assignments d
                              WHERE d.project_id=e.project_id AND d.staff_id=a.staff_id)
            RETURNING a.event_id
        )
        UPDATE schedule_events SET status='planned',version=version+1 WHERE id IN (SELECT event_id FROM lost);
    ELSIF operation NOT IN ('visit.create','visit.edit','visit.status') THEN
        RETURN NEW;
    END IF;

    INSERT INTO event_history(event_id,version,project_id,project_version,title,kind,status,
                              starts_at,ends_at,all_day,location,notes,staff_ids,removed_staff_ids)
    SELECT e.id,e.version,e.project_id,NEW.version,e.title,e.kind,e.status,
           e.starts_at,e.ends_at,e.all_day,e.location,e.notes,
           ARRAY(SELECT staff_id FROM event_assignments WHERE event_id=e.id ORDER BY staff_id),
           ARRAY(SELECT unnest(previous.staff_ids)
                 EXCEPT SELECT staff_id FROM event_assignments WHERE event_id=e.id ORDER BY 1)
    FROM schedule_events e
    LEFT JOIN event_history previous ON previous.event_id=e.id AND previous.version=e.version-1
    WHERE e.project_id=NEW.project_id AND NOT EXISTS (
        SELECT FROM event_history h WHERE h.event_id=e.id AND h.version=e.version
    );
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION record_schedule_changes() FROM PUBLIC;
CREATE TRIGGER project_schedule_changes AFTER INSERT ON project_history
FOR EACH ROW EXECUTE FUNCTION record_schedule_changes();
REVOKE ALL ON schedule_events,event_assignments,event_history FROM PUBLIC;

-- +goose Down
DROP TRIGGER project_schedule_changes ON project_history;
DROP FUNCTION record_schedule_changes();
DROP TABLE event_history,event_assignments,schedule_events;
