-- +goose Up
-- The work migration already constrains hold reason, terminal stages and
-- archive eligibility by stage. Search the smaller archive in queue order.
CREATE INDEX projects_archive ON projects(office_id,job_number,id)
    WHERE archived_at IS NOT NULL;

-- Remove stale pre-upgrade navigation state so restoring an old project
-- cannot resurrect a previous employee's recents.
DELETE FROM recent_projects r USING projects p
WHERE p.id=r.project_id AND p.archived_at IS NOT NULL;

-- +goose Down
DROP INDEX projects_archive;
