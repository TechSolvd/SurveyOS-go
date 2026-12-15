-- Synthetic employee access probes. Execute after the Goose up migration.
BEGIN;
DO $$
DECLARE
    north uuid := gen_random_uuid();
    south uuid := gen_random_uuid();
    ada uuid := gen_random_uuid();
    ari uuid := gen_random_uuid();
    ada_staff uuid := gen_random_uuid();
    ari_staff uuid := gen_random_uuid();
    ada_identity uuid;
    digest bytea := sha256('synthetic-session'::bytea);
    a text := 'https://workforce.invalid';
    b text := 'https://replacement.invalid';
BEGIN
    INSERT INTO offices (id, code, name, time_zone) VALUES
        (north, 'N', 'North', 'America/New_York'),
        (south, 'S', 'South', 'America/New_York');
    INSERT INTO users (id) VALUES (ada), (ari);
    INSERT INTO external_identities (issuer, subject, user_id) VALUES
        (a, 'Same', ada), (b, 'Same', ari), (a, 'same', ari);
    IF EXISTS (SELECT FROM employee_scope WHERE issuer = a AND subject = 'Same') THEN
        RAISE EXCEPTION 'A binding alone granted employee access';
    END IF;

    BEGIN
        INSERT INTO external_identities (issuer, subject, user_id) VALUES (a, 'Same', ari);
        RAISE EXCEPTION 'Duplicate identity accepted';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO external_identities (issuer, subject, user_id) VALUES (a, ' ', ari);
        RAISE EXCEPTION 'Blank identity accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;

    INSERT INTO staff (id, user_id, display_name) VALUES
        (ada_staff, ada, 'A Test'), (ari_staff, ari, 'A Test');
    INSERT INTO memberships (office_id, staff_id) VALUES
        (north, ada_staff), (south, ari_staff);
    BEGIN
        INSERT INTO role_grants VALUES (south, ada_staff, 'employee');
        RAISE EXCEPTION 'Foreign office grant accepted';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO role_grants VALUES (north, ada_staff, 'owner');
        RAISE EXCEPTION 'Unknown role accepted';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
    IF EXISTS (SELECT FROM employee_scope WHERE staff_id IN (ada_staff, ari_staff)) THEN
        RAISE EXCEPTION 'Membership alone granted access';
    END IF;
    INSERT INTO role_grants VALUES
        (north, ada_staff, 'employee'), (south, ari_staff, 'administrator');

    IF (SELECT count(*) FROM employee_scope WHERE issuer = a AND subject = 'Same') <> 1
       OR NOT EXISTS (SELECT FROM employee_scope WHERE issuer = a AND subject = 'Same'
         AND user_id = ada AND staff_id = ada_staff AND office_id = north
         AND role_code = 'employee' AND permission_code = 'dashboard.read')
       OR EXISTS (SELECT FROM employee_scope WHERE staff_id = ari_staff
         AND permission_code <> 'grants.manage')
       OR (SELECT count(*) FROM employee_scope WHERE staff_id = ari_staff) <> 2 THEN
        RAISE EXCEPTION 'Unexpected cross-user, cross-issuer or cross-office permissions';
    END IF;

    INSERT INTO memberships (office_id, staff_id) VALUES (south, ada_staff);
    INSERT INTO role_grants VALUES (south, ada_staff, 'billing');
    IF NOT EXISTS (SELECT FROM employee_scope WHERE staff_id = ada_staff
        AND office_id = south AND permission_code = 'billing.read')
       OR EXISTS (SELECT FROM employee_scope WHERE staff_id = ada_staff
        AND office_id = north AND permission_code = 'billing.read') THEN
        RAISE EXCEPTION 'Role escaped its office';
    END IF;
    SELECT id INTO STRICT ada_identity FROM external_identities
        WHERE issuer = a AND subject = 'Same';
    BEGIN
        INSERT INTO sessions (token_hash, identity_id, staff_id, staff_version, created_at, last_used_at, expires_at)
        VALUES ('short', ada_identity, ada_staff, 1, now(), now(), now() + interval '1 hour');
        RAISE EXCEPTION 'Short digest accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;

    INSERT INTO sessions (token_hash, identity_id, staff_id, staff_version, created_at, last_used_at, expires_at)
    VALUES (digest, ada_identity, ada_staff, 1, now(), now(), now() + interval '1 hour');
    IF (SELECT count(*) FROM current_employee_scope WHERE token_hash = digest) <> 2 THEN
        RAISE EXCEPTION 'Valid session lost active office grants';
    END IF;
    UPDATE sessions SET revoked_at = now() WHERE token_hash = digest;
    IF EXISTS (SELECT FROM current_employee_scope WHERE token_hash = digest) THEN
        RAISE EXCEPTION 'Revoked session accepted';
    END IF;
    UPDATE sessions SET revoked_at = NULL, created_at = now() - interval '1 hour',
        last_used_at = now() - interval '30 minutes' WHERE token_hash = digest;
    IF EXISTS (SELECT FROM current_employee_scope WHERE token_hash = digest) THEN
        RAISE EXCEPTION 'Idle session accepted';
    END IF;
    UPDATE sessions SET last_used_at = now() - interval '1 minute', expires_at = now()
        WHERE token_hash = digest;
    IF EXISTS (SELECT FROM current_employee_scope WHERE token_hash = digest) THEN
        RAISE EXCEPTION 'Expired session accepted';
    END IF;
    UPDATE sessions SET expires_at = now() + interval '1 hour', staff_id = ari_staff
        WHERE token_hash = digest;
    IF EXISTS (SELECT FROM current_employee_scope WHERE token_hash = digest) THEN
        RAISE EXCEPTION 'Session crossed identity and employee boundaries';
    END IF;
    UPDATE sessions SET staff_id = ada_staff WHERE token_hash = digest;
    UPDATE external_identities SET revoked_at = now() WHERE id = ada_identity;
    IF EXISTS (SELECT FROM current_employee_scope WHERE token_hash = digest) THEN
        RAISE EXCEPTION 'Session survived external binding revocation';
    END IF;
    UPDATE external_identities SET revoked_at = NULL WHERE id = ada_identity;
    UPDATE staff SET version = version + 1 WHERE id = ada_staff;
    IF EXISTS (SELECT FROM current_employee_scope WHERE token_hash = digest) THEN
        RAISE EXCEPTION 'Stale session accepted after grant version change';
    END IF;

    DELETE FROM role_grants WHERE staff_id = ada_staff AND office_id = north;
    IF EXISTS (SELECT FROM employee_scope WHERE staff_id = ada_staff AND office_id = north)
       OR NOT EXISTS (SELECT FROM employee_scope WHERE staff_id = ada_staff AND office_id = south) THEN
        RAISE EXCEPTION 'Role removal affected the wrong scope';
    END IF;
    UPDATE memberships SET ended_at = now() WHERE staff_id = ada_staff;
    IF EXISTS (SELECT FROM employee_scope WHERE staff_id = ada_staff) THEN
        RAISE EXCEPTION 'Ended membership still grants access';
    END IF;

    UPDATE external_identities SET revoked_at = now() WHERE issuer = b AND subject = 'Same';
    IF EXISTS (SELECT FROM employee_scope WHERE issuer = b AND subject = 'Same')
       OR NOT EXISTS (SELECT FROM employee_scope WHERE issuer = a AND subject = 'same') THEN
        RAISE EXCEPTION 'Incorrect identity revocation scope';
    END IF;
    UPDATE staff SET disabled_at = now() WHERE id = ari_staff;
    IF EXISTS (SELECT FROM employee_scope WHERE staff_id = ari_staff) THEN
        RAISE EXCEPTION 'Disabled employee retained access';
    END IF;
    UPDATE staff SET disabled_at = NULL WHERE id = ari_staff;
    UPDATE users SET disabled_at = now() WHERE id = ari;
    IF EXISTS (SELECT FROM employee_scope WHERE user_id = ari) THEN
        RAISE EXCEPTION 'Disabled application account retained access';
    END IF;
END $$;

-- The read path needs only the two views. Exercise it as a non-owner.
CREATE ROLE synthetic_employee_reader NOLOGIN;
GRANT USAGE ON SCHEMA public TO synthetic_employee_reader;
GRANT SELECT ON employee_scope, current_employee_scope TO synthetic_employee_reader;
SET LOCAL ROLE synthetic_employee_reader;
SELECT count(*) FROM employee_scope;
SELECT count(*) FROM current_employee_scope;
DO $$
BEGIN
    BEGIN
        PERFORM 1 FROM sessions;
        RAISE EXCEPTION 'Reader can inspect raw session rows';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        DELETE FROM role_grants WHERE false;
        RAISE EXCEPTION 'Reader can remove grants';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
ROLLBACK;
