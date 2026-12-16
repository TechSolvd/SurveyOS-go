-- +goose Up
ALTER TABLE document_evidence ADD CONSTRAINT evidence_project_decision UNIQUE(project_id,decision_id);

CREATE TABLE proposal_revisions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL,
    proposal_number text NOT NULL CHECK (proposal_number ~ '^P-[0-9]{6}$'),
    FOREIGN KEY(project_id,proposal_number) REFERENCES project_identifiers(project_id,job_number),
    revision integer NOT NULL CHECK (revision > 0),
    UNIQUE(project_id,revision),
    status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','sent','superseded','expired','accepted','rejected')),
    recipient text NOT NULL CHECK (btrim(recipient) <> ''),
    scope text NOT NULL CHECK (btrim(scope) <> ''),
    deliverables text NOT NULL CHECK (btrim(deliverables) <> ''),
    timeline text NOT NULL CHECK (btrim(timeline) <> ''),
    assumptions text NOT NULL,
    exclusions text NOT NULL,
    fee numeric NOT NULL CHECK (fee BETWEEN 0 AND 999999999999.99 AND scale(fee) <= 2),
    deposit numeric NOT NULL CHECK (deposit BETWEEN 0 AND fee AND scale(deposit) <= 2),
    valid_until date NOT NULL CHECK (isfinite(valid_until)),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(created_at)),
    sent_at timestamptz CHECK (isfinite(sent_at) AND sent_at >= created_at),
    decision_id uuid UNIQUE,
    FOREIGN KEY(project_id,decision_id) REFERENCES document_evidence(project_id,decision_id),
    decision_maker text CHECK (btrim(decision_maker) <> ''),
    decided_at timestamptz CHECK (isfinite(decided_at) AND decided_at >= sent_at),
    recorded_by uuid REFERENCES staff(id),
    recorded_at timestamptz CHECK (isfinite(recorded_at) AND recorded_at >= decided_at),
    CHECK (status IN ('superseded','expired') OR (status='draft') = (sent_at IS NULL)),
    CHECK (num_nonnulls(decision_id,decision_maker,decided_at,recorded_by,recorded_at) =
        CASE WHEN status IN ('accepted','rejected') THEN 5 ELSE 0 END)
);
CREATE UNIQUE INDEX proposal_active ON proposal_revisions(project_id)
    WHERE status IN ('draft','sent','accepted');
REVOKE ALL ON proposal_revisions FROM PUBLIC;

-- Terms and the original send time are permanent. A new draft is a new row.
-- +goose StatementBegin
CREATE FUNCTION guard_proposal_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' OR
        (OLD.id,OLD.project_id,OLD.proposal_number,OLD.revision,OLD.recipient,OLD.scope,OLD.deliverables,
         OLD.timeline,OLD.assumptions,OLD.exclusions,OLD.fee,OLD.deposit,OLD.valid_until,OLD.created_at)
        IS DISTINCT FROM
        (NEW.id,NEW.project_id,NEW.proposal_number,NEW.revision,NEW.recipient,NEW.scope,NEW.deliverables,
         NEW.timeline,NEW.assumptions,NEW.exclusions,NEW.fee,NEW.deposit,NEW.valid_until,NEW.created_at)
        OR (NEW.status <> 'sent' AND NEW.sent_at IS DISTINCT FROM OLD.sent_at)
        OR NOT ((OLD.status='draft' AND NEW.status IN ('sent','superseded','expired'))
             OR (OLD.status='sent' AND NEW.status IN ('accepted','rejected','superseded','expired'))) THEN
        RAISE EXCEPTION 'immutable proposal history' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER proposal_history BEFORE UPDATE OR DELETE ON proposal_revisions
    FOR EACH ROW EXECUTE FUNCTION guard_proposal_revision();

-- Runtime may convert only a project with a committed or in-transaction
-- acceptance backed by the exact same project's immutable evidence version.
-- +goose StatementBegin
CREATE FUNCTION accept_proposal_number(project uuid, expected_version bigint) RETURNS text
LANGUAGE plpgsql STRICT SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM proposal_revisions WHERE project_id=project AND status='accepted') THEN
        RAISE EXCEPTION 'proposal acceptance required' USING ERRCODE='23514';
    END IF;
    RETURN convert_proposal_number(project,expected_version);
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION accept_proposal_number(uuid,bigint), guard_proposal_revision() FROM PUBLIC;

-- +goose Down
DROP FUNCTION accept_proposal_number(uuid,bigint);
DROP TABLE proposal_revisions;
DROP FUNCTION guard_proposal_revision();
ALTER TABLE document_evidence DROP CONSTRAINT evidence_project_decision;
