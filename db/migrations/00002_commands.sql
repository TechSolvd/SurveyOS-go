-- +goose Up
CREATE TABLE audit_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    occurred_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(occurred_at)),
    request_id uuid NOT NULL,
    actor_id uuid REFERENCES staff (id),
    office_id uuid REFERENCES offices (id),
    action text NOT NULL CHECK (btrim(action) <> ''),
    target_kind text NOT NULL CHECK (btrim(target_kind) <> ''),
    target_id uuid,
    target_version bigint CHECK (target_version > 0),
    outcome text NOT NULL CHECK (btrim(outcome) <> ''),
    reason_code text,
    change_facts jsonb CHECK (jsonb_typeof(change_facts) = 'object')
);
CREATE INDEX audit_events_office ON audit_events (office_id, occurred_at DESC, id DESC);
CREATE INDEX audit_events_target ON audit_events (office_id, target_kind, target_id, occurred_at);
CREATE INDEX audit_events_actor ON audit_events (actor_id, occurred_at);
CREATE INDEX audit_events_request ON audit_events (request_id);

-- +goose StatementBegin
CREATE FUNCTION reject_audit_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Audit history is append-only' USING ERRCODE = '42501';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER audit_append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON audit_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();

CREATE TABLE command_receipts (
    staff_id uuid NOT NULL REFERENCES staff (id),
    operation text NOT NULL CHECK (btrim(operation) <> ''),
    request_key text NOT NULL CHECK (length(request_key) BETWEEN 1 AND 128),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    resource_id uuid NOT NULL,
    result_version bigint NOT NULL CHECK (result_version > 0),
    status_code smallint NOT NULL CHECK (status_code BETWEEN 200 AND 299),
    expires_at timestamptz NOT NULL DEFAULT (statement_timestamp() + interval '24 hours') CHECK (isfinite(expires_at)),
    PRIMARY KEY (staff_id, operation, request_key)
);
CREATE INDEX command_receipts_expiry ON command_receipts (expires_at);
REVOKE ALL ON audit_events, command_receipts FROM PUBLIC;
REVOKE ALL ON FUNCTION reject_audit_mutation() FROM PUBLIC;

-- +goose Down
DROP TABLE command_receipts, audit_events;
DROP FUNCTION reject_audit_mutation();
