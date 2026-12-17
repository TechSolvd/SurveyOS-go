-- +goose Up
-- Allocation determines the initial stage for every writer, including lead conversion.
ALTER TABLE projects ALTER COLUMN stage DROP DEFAULT;
-- +goose StatementBegin
CREATE FUNCTION initialize_project_stage() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, public, pg_temp AS $$
BEGIN
    IF TG_OP='INSERT' AND NEW.stage IS NULL THEN
        NEW.stage := CASE WHEN NEW.job_number LIKE 'P-%' THEN 'quote' ELSE 'research' END;
    ELSIF NEW.stage='quote' AND NEW.job_number NOT LIKE 'P-%' THEN
        RAISE EXCEPTION 'Only proposals can enter quote' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION initialize_project_stage() FROM PUBLIC;
CREATE TRIGGER project_initial_stage BEFORE INSERT OR UPDATE OF stage ON projects
FOR EACH ROW EXECUTE FUNCTION initialize_project_stage();

-- Preserve existing numbers, holds, private documents and immutable history.
-- Only original direct allocations are eligible, never converted proposals.
WITH activated AS (
    UPDATE projects p SET stage='research', stage_entered_at=statement_timestamp(), version=version+1
    WHERE p.stage='quote' AND p.job_number NOT LIKE 'P-%'
      AND NOT EXISTS (SELECT FROM project_identifiers i
                      WHERE i.project_id=p.id AND i.job_number LIKE 'P-%')
    RETURNING id,office_id,version,held_at
), events AS (
    INSERT INTO audit_events(request_id,office_id,action,target_kind,target_id,target_version,outcome,change_facts)
    SELECT gen_random_uuid(),office_id,'project.activate_direct','project',id,version,'success',
           '{"previousStage":"quote","stage":"research"}'::jsonb FROM activated
    RETURNING id,target_id
)
INSERT INTO project_history(project_id,version,event_id,stage,held,archived,reason)
SELECT a.id,a.version,e.id,'research',a.held_at IS NOT NULL,false,'Direct job activation'
FROM activated a JOIN events e ON e.target_id=a.id;

-- +goose Down
-- Do not rewind active work or erase its audit history.
DROP TRIGGER project_initial_stage ON projects;
DROP FUNCTION initialize_project_stage();
ALTER TABLE projects ALTER COLUMN stage SET DEFAULT 'quote';
