-- Disposable PostgreSQL only. Never commit the synthetic numbers or fixtures.
BEGIN;
SET LOCAL TIME ZONE 'Asia/Tokyo';
DO $$
DECLARE
    before_reset timestamptz := '2027-01-01 04:59:59Z';
    after_reset timestamptz := '2027-01-01 05:00:00Z';
    n uuid := gen_random_uuid();
    s uuid := gen_random_uuid();
    client uuid := gen_random_uuid();
    proposal uuid := gen_random_uuid();
    direct uuid := gen_random_uuid();
    job text;
BEGIN
    BEGIN
        UPDATE company_numbering_settings SET time_zone='Not/AZone';
        RAISE EXCEPTION 'Unknown company zone was accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    INSERT INTO offices (id,code,name,time_zone)
        VALUES (n,'N','North','Asia/Tokyo'), (s,'S','South','Pacific/Honolulu');
    INSERT INTO clients(id,office_id,kind,name) VALUES (client,n,'organization','Fixture Co');
    INSERT INTO contacts (client_id,name,email,is_primary) VALUES (client,'One','one@example.invalid',true);
    BEGIN
        INSERT INTO contacts(client_id,name,email,is_primary) VALUES (client,'Two','two@example.invalid',true);
        RAISE EXCEPTION 'Two active primary contacts';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    UPDATE contacts SET retired_at = now() WHERE client_id = client;
    INSERT INTO contacts(client_id,name,email,is_primary) VALUES (client,'Two','two@example.invalid',true);

    -- A failed write must not consume a number, even at the year boundary.
    BEGIN
        INSERT INTO projects(office_id,client_id,job_number,name,service,site_address)
            VALUES (s,client,allocate_job_number_at(true,before_reset),'Wrong office','Survey','Fixture');
        RAISE EXCEPTION 'Foreign client accepted';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
    INSERT INTO projects(id,office_id,client_id,job_number,name,service,site_address)
        VALUES (proposal,n,client,allocate_job_number_at(true,before_reset),'Proposal','Survey','Fixture')
        RETURNING job_number INTO job;
    IF job <> 'P-260001' THEN RAISE EXCEPTION 'Unexpected proposal %',job; END IF;
    INSERT INTO projects(id,office_id,client_id,job_number,name,service,site_address)
        VALUES (direct,n,client,allocate_job_number_at(false,before_reset),'Project','Survey','Fixture')
        RETURNING job_number INTO job;
    IF job <> '260002' THEN RAISE EXCEPTION 'Unexpected project %',job; END IF;
    IF (SELECT stage FROM projects WHERE id=direct) <> 'research' OR
       (SELECT stage FROM projects WHERE id=proposal) <> 'quote' THEN
        RAISE EXCEPTION 'Only proposals start in quote';
    END IF;
    IF allocate_job_number_at(false,after_reset) <> '270001' THEN RAISE EXCEPTION 'Year reset failed'; END IF;
    BEGIN
        PERFORM allocate_job_number_at(true,'2126-05-01 00:00:00Z');
        RAISE EXCEPTION 'Century rollover reused a prefix';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    BEGIN
        PERFORM convert_proposal_number(proposal,2);
        RAISE EXCEPTION 'Stale conversion accepted';
    EXCEPTION WHEN no_data_found THEN NULL;
    END;
    IF convert_proposal_number(proposal,1) <> '260001' THEN RAISE EXCEPTION 'Acceptance changed digits'; END IF;
    BEGIN
        PERFORM convert_proposal_number(proposal,1);
        RAISE EXCEPTION 'Repeated conversion accepted';
    EXCEPTION WHEN no_data_found THEN NULL;
    END;
    IF (SELECT array_agg(job_number ORDER BY job_number) FROM project_identifiers WHERE project_id=proposal)
       IS DISTINCT FROM ARRAY['260001','P-260001'] THEN
        RAISE EXCEPTION 'Missing proposal or project history';
    END IF;
    IF allocate_job_number_at(true,before_reset) <> 'P-260003' THEN RAISE EXCEPTION 'Conversion consumed a number'; END IF;
    BEGIN
        UPDATE projects SET job_number='260099' WHERE id=direct;
        RAISE EXCEPTION 'Project renumbered';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO projects(office_id,client_id,job_number,name,service,site_address)
            VALUES (n,client,'260099','Hand-entered','Survey','Fixture');
        RAISE EXCEPTION 'Arbitrary number accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        DELETE FROM project_identifiers WHERE project_id=proposal;
        RAISE EXCEPTION 'Identifier history deleted';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    UPDATE projects SET stage='cancelled', archived_at=now() WHERE id=direct;
    UPDATE annual_job_counters SET last_value=0 WHERE year=2026;
    IF allocate_job_number_at(true,before_reset) <> 'P-260004' THEN
        RAISE EXCEPTION 'Reused cancelled or archived digits';
    END IF;
    UPDATE company_numbering_settings SET time_zone='America/Los_Angeles';
    IF allocate_job_number_at(false,after_reset) <> '260005' THEN RAISE EXCEPTION 'Company zone ignored'; END IF;
    UPDATE annual_job_counters SET last_value=9998 WHERE year=2026;
    IF allocate_job_number_at(false,before_reset) <> '269999' THEN RAISE EXCEPTION 'Last number unavailable'; END IF;
    BEGIN
        PERFORM allocate_job_number_at(true,before_reset);
        RAISE EXCEPTION 'Sequence wrapped';
    EXCEPTION WHEN numeric_value_out_of_range THEN NULL;
    END;
END $$;
ROLLBACK;
