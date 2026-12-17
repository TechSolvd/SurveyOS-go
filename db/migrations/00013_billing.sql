-- +goose Up
CREATE TABLE invoices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    office_id uuid NOT NULL,
    project_id uuid NOT NULL,
    FOREIGN KEY (office_id,project_id) REFERENCES projects(office_id,id),
    invoice_number text NOT NULL CHECK (invoice_number = upper(btrim(invoice_number)) AND invoice_number <> ''),
    UNIQUE (office_id,invoice_number),
    status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','sent','void')),
    amount numeric NOT NULL CHECK (amount > 0 AND amount <= 999999999999.99 AND scale(amount)<=2),
    issued_on date CHECK (isfinite(issued_on)),
    due_on date CHECK (isfinite(due_on) AND due_on>=issued_on),
    billing_recipient text NOT NULL CHECK (btrim(billing_recipient)<>''),
    notes text,
    void_reason text CHECK (btrim(void_reason)<>''),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    CHECK ((status='void')=(void_reason IS NOT NULL)),
    CHECK ((issued_on IS NULL)=(due_on IS NULL)),
    CHECK (status='void' OR (status='sent')=(issued_on IS NOT NULL))
);
CREATE INDEX invoice_project ON invoices(project_id);
CREATE INDEX invoice_due ON invoices(office_id,status,due_on,id);
CREATE TABLE payments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id uuid NOT NULL REFERENCES invoices(id),
    amount numeric NOT NULL CHECK (amount>0 AND amount <= 999999999999.99 AND scale(amount)<=2),
    paid_on date NOT NULL CHECK (isfinite(paid_on)),
    reference text NOT NULL CHECK (reference=btrim(reference) AND reference<>''),
    UNIQUE (invoice_id,reference),
    recorded_by uuid NOT NULL REFERENCES staff(id),
    reversed_at timestamptz CHECK (isfinite(reversed_at)),
    reversed_by uuid REFERENCES staff(id),
    reversal_reason text CHECK (btrim(reversal_reason)<>''),
    CHECK (num_nonnulls(reversed_at,reversed_by,reversal_reason) IN (0,3))
);
-- The runtime can transition invoices and reverse payments, but even a
-- second update with a different reason may never rewrite issued history.
-- +goose StatementBegin
CREATE FUNCTION preserve_billing_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'billing history is permanent' USING ERRCODE='23514';
    ELSIF TG_TABLE_NAME = 'payments' THEN
        IF OLD.reversed_at IS NOT NULL OR NEW.reversed_at IS NULL OR
           (NEW.id,NEW.invoice_id,NEW.amount,NEW.paid_on,NEW.reference,NEW.recorded_by)
           IS DISTINCT FROM (OLD.id,OLD.invoice_id,OLD.amount,OLD.paid_on,OLD.reference,OLD.recorded_by) THEN
            RAISE EXCEPTION 'immutable payment' USING ERRCODE='23514';
        END IF;
    ELSIF (NEW.id,NEW.office_id,NEW.project_id,NEW.invoice_number,NEW.amount,NEW.billing_recipient,NEW.notes)
            IS DISTINCT FROM (OLD.id,OLD.office_id,OLD.project_id,OLD.invoice_number,OLD.amount,OLD.billing_recipient,OLD.notes)
        OR (OLD.status='sent' AND (NEW.issued_on,NEW.due_on) IS DISTINCT FROM (OLD.issued_on,OLD.due_on))
        OR (OLD.status='void' AND (NEW.status,NEW.issued_on,NEW.due_on,NEW.void_reason)
            IS DISTINCT FROM (OLD.status,OLD.issued_on,OLD.due_on,OLD.void_reason)) THEN
        RAISE EXCEPTION 'immutable invoice' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION preserve_billing_history() FROM PUBLIC;
CREATE TRIGGER preserve_invoice BEFORE UPDATE OR DELETE ON invoices
    FOR EACH ROW EXECUTE FUNCTION preserve_billing_history();
CREATE TRIGGER preserve_payment BEFORE UPDATE OR DELETE ON payments
    FOR EACH ROW EXECUTE FUNCTION preserve_billing_history();

-- One row per invoice, even with multiple receipts, crew and visits.
CREATE VIEW invoice_balances WITH (security_invoker=true) AS
SELECT i.*,r.collected,
       CASE WHEN i.status='sent' THEN i.amount-r.collected ELSE 0 END balance
FROM invoices i CROSS JOIN LATERAL (
    SELECT coalesce(sum(amount),0) collected FROM payments
    WHERE invoice_id=i.id AND reversed_at IS NULL
) r;
REVOKE ALL ON invoices,payments,invoice_balances FROM PUBLIC;
-- +goose Down
DROP VIEW invoice_balances;
DROP TABLE payments, invoices;
DROP FUNCTION preserve_billing_history();
