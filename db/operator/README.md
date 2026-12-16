# Reviewed employee access operations

Use `apply.sql` only with a named, reviewed PostgreSQL operator account
separate from the application and migration accounts. A database operator
can change every employee's access. Do not expose these commands in the
employee API. Never give the runtime operator privileges. Use only synthetic
employees during development. No legacy import is permitted.

Review the exact workforce issuer and case-sensitive subject against the
approved Kinde tenant and the local staff and office records. Confirm mandatory
MFA and the recovery owner. No email or display name establishes ownership.
The script does not contact Kinde. Supply a fresh random review UUID as
`request_id` for each operation. Record the reviewer, named operator, reason
and proposed changes under that UUID in the restricted operator log.

Run PostgreSQL 19 `psql -X` against the selected migrated database in a
dedicated process. The following commands use synthetic values. For sensitive
personnel fields use protected psql input instead of shell arguments or
history. Keep credentials outside scripts, transcripts and Git.

```bash
# Create a new office with a new administrator and no business role.
psql -X -f db/operator/apply.sql -v request_id="$(uuidgen)" -v operation=bootstrap \
  -v code=N -v name=North -v time_zone=America/New_York \
  -v issuer=https://login.invalid -v subject=ada -v display_name='Ada Test'

# Substitute the office UUID returned above.
psql -X -f db/operator/apply.sql -v request_id="$(uuidgen)" -v operation=provision \
  -v office_id="$north" -v issuer=https://login.invalid -v subject=cal \
  -v display_name='Cal Test'

# Use the existing staff UUID, current version and another reviewed office.
psql -X -f db/operator/apply.sql -v request_id="$(uuidgen)" -v operation=add-office \
  -v office_id="$south" -v staff_id="$cal" -v expected_version=1

# Recheck the latest version first, including intervening administrator writes.
psql -X -f db/operator/apply.sql -v request_id="$(uuidgen)" -v operation=disable \
  -v staff_id="$cal" -v expected_version=2
```

Both `provision` and `add-office` create membership without grants. An office
administrator grants permissions separately. Existing memberships, including
ended memberships, go through the administrator workflow. A new membership
for existing staff bumps the staff version and revokes prior sessions.

Global disablement locks the affected offices in UUID order before staff.
It refuses to remove the last eligible administrator in any office. First
appoint a reviewed replacement through the office administrator workflow.
Disablement revokes every local binding and session, ends active memberships,
removes all grants and retains the original UUIDs and history. It clears
recents and current duties across every office, releases unfinished tasks
and records each affected project change. Supply EXECUTE on
`revoke_work_access(uuid,uuid,uuid,uuid,boolean)` plus the corresponding work
table privileges to the operator. Include INSERT on audit_events and SELECT (id) on audit_events for the returned event ID. The function runs as the caller. Terminate
provider access separately. No reactivation or provider transfer is implied.

Each successful operation records the staff UUID, resulting version, database
login role OID and request UUID. Disablement records both a restricted global
event and a summary for each affected active office. Operators need no staff
identity. Preserve the mapping of operator role OIDs in restricted records.
A failure rolls back the entire transaction. A zero-row guard, stale version
or repeated request ID stops psql. Record failures in the operator log.
After any uncertain outcome reconcile by request ID in `audit_events` and
inspect current state before another attempt. These are one-use operator
reviews outside the staff command-replay API.

Run `bash operator/test.sh` only from the extracted database archive in the
disposable test container. It clones the migrated, idle `surveyos` database
into a private fixture and drops that fixture on exit.
