-- Synthetic F04 constraints, including failed conversions and retained history.
BEGIN;
DO $$
DECLARE
    north uuid := gen_random_uuid();
    south uuid := gen_random_uuid();
    actor uuid := gen_random_uuid();
    inquiry uuid := gen_random_uuid();
    intake jsonb := '{"prospectName":"Fixture","service":"Survey","phone":"5550100"}';
BEGIN
    INSERT INTO offices(id,code,name,time_zone)
        VALUES (north,'N','North','UTC'), (south,'S','South','UTC');
    INSERT INTO users(id) VALUES (actor);
    INSERT INTO staff(id,user_id,display_name) VALUES (actor,actor,'Synthetic');
    INSERT INTO memberships(office_id,staff_id) VALUES (north,actor);
    INSERT INTO clients(id,office_id,kind,name)
        VALUES (north,north,'person','North'), (south,south,'person','South');

    BEGIN
        INSERT INTO leads(office_id,owner_id,prospect_name,phone,service,original_inquiry)
            VALUES (south,actor,'Fixture','5550100','Survey',intake);
        RAISE EXCEPTION 'Lead owner outside office accepted';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
    INSERT INTO leads(id,office_id,owner_id,prospect_name,phone,service,original_inquiry,estimated_fee)
        VALUES (inquiry,north,actor,'Fixture','5550100','Survey',intake,999999999999.99);
    IF NOT EXISTS (SELECT FROM leads WHERE id=inquiry AND status='new' AND priority='normal'
                   AND version=1 AND next_followup_at IS NULL) THEN
        RAISE EXCEPTION 'Unexpected intake defaults';
    END IF;
    BEGIN
        UPDATE leads SET phone=NULL WHERE id=inquiry;
        RAISE EXCEPTION 'Final contact channel removed';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        UPDATE leads SET estimated_fee='NaN' WHERE id=inquiry;
        RAISE EXCEPTION 'Nonfinite estimate accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        UPDATE leads SET original_inquiry='{}' WHERE id=inquiry;
        RAISE EXCEPTION 'Intake overwritten';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        UPDATE leads SET status='qualified' WHERE id=inquiry;
        RAISE EXCEPTION 'Qualified without site';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        UPDATE leads SET archived_at=now() WHERE id=inquiry;
        RAISE EXCEPTION 'Open inquiry archived';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        UPDATE leads SET status='converted',site_address='Fixture',version=2 WHERE id=inquiry;
        RAISE EXCEPTION 'Conversion before qualification accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    INSERT INTO followups(lead_id,staff_id,channel,happened_at,outcome,note,next_followup_at)
        VALUES (inquiry,actor,'phone',now(),'answered','Fixture note',now());
    BEGIN
        DELETE FROM followups WHERE lead_id=inquiry;
        RAISE EXCEPTION 'Attempt deleted';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    UPDATE leads SET status='contacted',next_followup_at=now(),version=2 WHERE id=inquiry;
    BEGIN
        UPDATE leads SET status='lost',version=3 WHERE id=inquiry;
        RAISE EXCEPTION 'Lost record retained reminder';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    UPDATE leads SET prospect_name='Edited',site_address='Fixture',status='qualified',version=3 WHERE id=inquiry;
    BEGIN
        UPDATE leads SET site_address=NULL WHERE id=inquiry;
        RAISE EXCEPTION 'Qualified lead lost site';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO projects(office_id,client_id,lead_id,job_number,name,service,site_address)
            VALUES (south,south,inquiry,allocate_job_number(true),'Foreign','Survey','Fixture');
        RAISE EXCEPTION 'Cross-office conversion accepted';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
    INSERT INTO projects(office_id,client_id,lead_id,job_number,name,service,site_address)
        VALUES (north,north,inquiry,allocate_job_number(false),'Local','Survey','Fixture');
    UPDATE leads SET status='converted',next_followup_at=NULL,version=4 WHERE id=inquiry;
    BEGIN
        INSERT INTO projects(office_id,client_id,lead_id,job_number,name,service,site_address)
            VALUES (north,north,inquiry,allocate_job_number(true),'Duplicate','Survey','Fixture');
        RAISE EXCEPTION 'Duplicate conversion accepted';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    BEGIN
        UPDATE leads SET notes='Changed after conversion' WHERE id=inquiry;
        RAISE EXCEPTION 'Terminal record edited';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        UPDATE leads SET notes='Combined edit',archived_at=now(),version=5 WHERE id=inquiry;
        RAISE EXCEPTION 'Archive changed inquiry details';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    UPDATE leads SET archived_at=now(),version=5 WHERE id=inquiry;
    IF NOT EXISTS (SELECT FROM leads l JOIN projects p ON p.lead_id=l.id
                   JOIN followups f ON f.lead_id=l.id
                   WHERE l.id=inquiry AND l.archived_at IS NOT NULL AND l.original_inquiry=intake
                     AND l.next_followup_at IS NULL AND f.next_followup_at IS NOT NULL
                     AND p.stage='research') THEN
        RAISE EXCEPTION 'Conversion history lost';
    END IF;
END $$;
ROLLBACK;
