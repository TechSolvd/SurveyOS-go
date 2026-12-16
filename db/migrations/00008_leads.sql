-- +goose Up
CREATE TABLE leads (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    office_id uuid NOT NULL REFERENCES offices (id),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp() CHECK (isfinite(created_at)),
    original_inquiry jsonb NOT NULL CHECK (jsonb_typeof(original_inquiry) = 'object'),
    owner_id uuid,
    prospect_name text NOT NULL CHECK (prospect_name ~ '^[^[:space:]](.*[^[:space:]])?$'),
    company text CHECK (company ~ '^[^[:space:]](.*[^[:space:]])?$'),
    email text CHECK (email ~ '^[^[:space:]]+$'),
    phone text CHECK (phone ~ '^[^[:space:]](.*[^[:space:]])?$'),
    service text NOT NULL CHECK (service ~ '^[^[:space:]](.*[^[:space:]])?$'),
    site_address text CHECK (site_address ~ '^[^[:space:]](.*[^[:space:]])?$'),
    county text CHECK (county ~ '^[^[:space:]](.*[^[:space:]])?$'),
    source text CHECK (source ~ '^[^[:space:]](.*[^[:space:]])?$'),
    priority text NOT NULL DEFAULT 'normal' CHECK (priority IN ('high','normal','low')),
    status text NOT NULL DEFAULT 'new' CHECK (status IN ('new','contacted','needs_details','qualified','lost','converted')),
    estimated_fee numeric(14,2) CHECK (estimated_fee >= 0 AND estimated_fee <> 'NaN'),
    next_followup_at timestamptz CHECK (isfinite(next_followup_at)),
    notes text CHECK (notes ~ '[^[:space:]]'),
    archived_at timestamptz CHECK (isfinite(archived_at)),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (office_id,id),
    FOREIGN KEY (office_id,owner_id) REFERENCES memberships (office_id,staff_id),
    CHECK (email IS NOT NULL OR phone IS NOT NULL),
    CHECK (status NOT IN ('qualified','converted') OR site_address IS NOT NULL),
    CHECK (status NOT IN ('lost','converted') OR next_followup_at IS NULL),
    CHECK (archived_at IS NULL OR status IN ('lost','converted'))
);
CREATE INDEX leads_queue ON leads (office_id,status,next_followup_at,id);
CREATE INDEX leads_owner ON leads (office_id,owner_id);

-- Preserve intake independently of later corrections. Terminal rows support
-- only a single archive operation, with the accompanying version change.
CREATE TRIGGER preserve_inquiry BEFORE UPDATE OF original_inquiry OR DELETE OR TRUNCATE ON leads
FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();

-- +goose StatementBegin
CREATE FUNCTION check_lead_transition() RETURNS trigger LANGUAGE plpgsql
SET search_path = pg_catalog, public, pg_temp AS $$
BEGIN
    IF OLD.status IN ('lost','converted') THEN
        IF OLD.archived_at IS NOT NULL OR NEW.archived_at IS NULL
           OR NEW.version <> OLD.version + 1
           OR (to_jsonb(NEW) - 'archived_at' - 'version') <> (to_jsonb(OLD) - 'archived_at' - 'version') THEN
            RAISE EXCEPTION 'Terminal lead supports only archive' USING ERRCODE = '23514';
        END IF;
    ELSIF NEW.archived_at IS NOT NULL OR (NEW.status = 'converted' AND OLD.status <> 'qualified') THEN
        RAISE EXCEPTION 'Invalid lead transition' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER lead_transition BEFORE UPDATE ON leads
FOR EACH ROW EXECUTE FUNCTION check_lead_transition();
REVOKE ALL ON FUNCTION check_lead_transition() FROM PUBLIC;

CREATE TABLE followups (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    lead_id uuid NOT NULL REFERENCES leads (id),
    staff_id uuid NOT NULL REFERENCES staff (id),
    happened_at timestamptz NOT NULL CHECK (isfinite(happened_at)),
    channel text NOT NULL CHECK (channel ~ '[^[:space:]]'),
    outcome text NOT NULL CHECK (outcome ~ '[^[:space:]]'),
    note text CHECK (note ~ '[^[:space:]]'),
    next_followup_at timestamptz CHECK (isfinite(next_followup_at))
);
CREATE INDEX followups_lead ON followups (lead_id,happened_at,id);
CREATE TRIGGER followups_immutable BEFORE UPDATE OR DELETE OR TRUNCATE ON followups
FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();

ALTER TABLE projects ADD COLUMN lead_id uuid UNIQUE,
    ADD FOREIGN KEY (office_id,lead_id) REFERENCES leads (office_id,id);

-- +goose Down
ALTER TABLE projects DROP COLUMN lead_id;
DROP TABLE followups, leads;
DROP FUNCTION check_lead_transition();
