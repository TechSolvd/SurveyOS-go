-- Fail on an unexpected server, missing integrity enforcement or failed rollback.
BEGIN;
CREATE TEMP TABLE smoke (id integer PRIMARY KEY);
INSERT INTO smoke VALUES (1);
DO $$
BEGIN
    IF current_setting('server_version_num')::integer / 10000 <> 19
        OR current_database() <> 'surveyos'
        OR current_setting('listen_addresses') <> '' THEN
        RAISE EXCEPTION 'Unexpected test database';
    END IF;

    BEGIN
        INSERT INTO smoke VALUES (1);
        RAISE EXCEPTION 'Duplicate key accepted';
    EXCEPTION WHEN unique_violation THEN
        NULL;
    END;
END $$;
ROLLBACK;

DO $$
BEGIN
    IF to_regclass('pg_temp.smoke') IS NOT NULL THEN
        RAISE EXCEPTION 'Temporary table survived rollback';
    END IF;
END $$;
