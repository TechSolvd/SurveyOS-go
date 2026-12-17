# Operating private documents

[ADR 0005](adr/0005-documents.md) covers Phase 1 employee documents. There are
no browser storage credentials, bucket links, presigned URLs or customer routes.

History presents a scanned version with a missing or corrupt object as
`unavailable`. It remains visible for investigation. Only usable versions
appear in evidence selection or receive the current ready label. A successful
integrity recheck restores eligibility without changing the original scan
or version identity. The server rechecks eligibility on attachment.

## Returning to an interrupted command

Within the current workspace, reopening a project category or storage
settings shows a dismissible notice for a rejected command. Only its
status remains in memory until dismissal, another submission, loss of
access or session end. A definitive rejection never triggers a replay.

A JSON 413 reports the configured upload limit was exceeded. A gateway
returning HTML instead leaves the generated client unable to confirm the
outcome. As with a lost connection, use **Retry** in the same workspace
to send the original request with the same key. Reloading the page clears
in-memory requests. Check current records before starting over. Confirm
gateway response behavior during deployment without logging payloads.

## Deployment

1. Apply Goose migrations in order. Apply `db/runtime.sql` and `db/scanner.sql`
   as owner with psql variables `runtime` and `scanner` naming **different**
   dedicated roles. Use the same database. Keep DDL, role administration and
   unrestricted audit access outside both identities. The deployment operator
   grants system storage authority by inserting the reviewed staff UUID in
   `storage_administrators` and revokes it by deleting the row. Record that
   change in the operator audit trail. The user also needs an active local
   administrator assignment. A storage grant supplies no document access.
2. Inject `SURVEYOS_STORAGE_KEY` from an external secret manager as standard
   base64 of 32 random bytes. All replicas and the scan worker must agree.
   AES-256-GCM uses fresh random nonces and authenticates backend ID and
   immutable provider coordinates. Preserve the master key separately from
   database backups. To change that key, schedule a coordinated rewrap of
   encrypted rows and validate recovery before removing the previous key.
   A provider key rotation uses the live admin interface and leaves the
   master key unchanged. Never capture request bodies or authorization
   headers at the gateway, database, provider or tracing layer.
3. Configure `SURVEYOS_SCANNER_DATABASE_URL` for the restricted release role.
   Mount an isolated ClamAV daemon's private Unix socket at an absolute
   `SURVEYOS_CLAMD_SOCKET`. Restrict socket permissions. Give the daemon no
   database or provider credentials, document mounts or outbound sample
   submission. Maintain current signatures separately. Configure StreamMaxLength,
   MaxFileSize and MaxScanSize for the upload ceiling and enable AlertExceedsMax.
   Only an exact clean INSTREAM result within 15 seconds permits release.
   Absent worker configuration leaves files quarantined. Alert on worker errors,
   missing signatures, aged quarantine and repeated failed scan audits.
4. Install Linux qpdf 11+ and util-linux prlimit in the runtime. Provide
   /proc/self/fd and private temporary space outside served directories.
   The PDF parser uses an unlinked descriptor, a five-second deadline,
   resource limits and an 8 MiB structural metadata ceiling. Authenticated uploads have two minutes to transfer and three minutes overall. Images are
   limited to 16 megapixels. `SURVEYOS_UPLOAD_MAX_BYTES` accepts 1 through
   26214400, default 26214400. Invalid configuration closes intake. Size
   the TLS edge for the file plus 32 KiB of multipart overhead. Allow for
   four concurrent bounded in-memory transfers per process, at most two per staff member, and worker buffers.
   Do not proxy-cache attachments. Keep the local development root private
   and outside web/dist. Set `SURVEYOS_STORAGE_ROOT` to its existing absolute
   directory only for development or testing.

## Configure and change providers

Use Storage administration to create a named backend. For S3 enter the
regional HTTPS API origin without a bucket, path or query, signing region,
bucket, addressing style and both keys. Use the provider's S3 API settings
for Backblaze B2 (preferred), Amazon S3, Cloudflare R2, Vultr Object Storage,
DigitalOcean Spaces or a compatible service. A bucket must use 3–63 lowercase
letters, digits or internal hyphens. Use a dedicated private bucket. Disable
public ACLs, website access, anonymous listing, public aliases and CDN
publication. Require TLS and private encryption at rest. Grant object GET
and PUT and deletion only for the probe- prefix. Verify exclusive writes,
checksums, denial through every public origin and recovery against the actual
provider before release. No live provider is part of deterministic CI.

Custom endpoints require trusted certificates. The transport checks all
resolved IPs at connection time and dials checked literals. Redirects and
environment proxies are disabled. Only explicitly trusted private DNS hosts
may reach private ranges. Configure exact comma-separated base hosts in
`SURVEYOS_STORAGE_TRUSTED_HOSTS` and enforce an egress allowlist externally.
Keep metadata and management planes inaccessible.

Check connectivity before enabling. Health records the most recent probe.
It writes a random canary, verifies readback and anonymous denial, then
deletes the canary. S3 writes repeat the privacy probe. The first enabled
backend becomes primary. Switch primary before disabling the previous one
when another backend is enabled. Disabling the last pauses new uploads.
Old versions read their own locations even if disabled. Rotate using a
fresh pair, verify access and revoke the previous pair at the provider.
The service probes new credentials before replacing the ciphertext. To
change a location create another backend and migrate. No application restart
is involved.

## Migration and recovery

Select a non-primary source and a healthy enabled destination. Let pending
uploads finish first. Jobs sharing either backend cannot overlap. The worker
claims one immutable version at a time, checks source length and SHA-256,
copies under its opaque key, then reads back and verifies the destination.
A fenced transaction moves the reference, records retained source ownership,
advances progress and writes audit. Readers continue using the source until
commit. Pause invalidates the current lease. A copied object may already
exist on resume. It is accepted only after verification and privacy checks.
After interruption, leases expire in two minutes. Four attempts per version
include the initial attempt and delays of 10, 20 and 40 seconds. Inspect
the failure code and repair connectivity, credentials or corrupt copies
before retry. A failed job still reserves its backends. Retirement requires
a disabled backend with no pending uploads, version references or unfinished
jobs. It removes live credentials and retains the location record.

Reconcile a private provider inventory with document_versions by backend
and key, including rejected and retired versions. Compare length and SHA-256
against actual bytes. Restore missing or damaged objects only from a verified
copy. An expired upload reservation moves to storage_orphans after an hour,
well beyond the HTTP deadline. Investigate whether that object exists.
Treat storage_retained as intentional copies. Check unfinished jobs for
copies awaiting publication, including paused jobs. Classify stale probe-
and local .pending- files separately. Never remove a referenced object.
Quarantine unmatched inventory for operator review after the grace period.
No automatic purge is authorized. Require approved retention, legal-hold,
backup and destruction rules before removing any copy or decommissioning a
bucket. Rehearse coordinated PostgreSQL, key and object restore in isolation.

## Offline recovery exercise and incident response

Run `just test-integration` after `just build`. TestPrivateStorageRecovery
uses disposable PostgreSQL and private directories. It switches the primary
during an upload and races two replacements, then performs the following
exercise with synthetic data.

1. Quiesce writers and workers. Capture a coordinated pg_dump archive and
   the inventory and bytes of both locations, including reservations.
2. Restore into an isolated empty database and separate private root. Revoke
   restored sessions before permitting new authentication. Verify runtime
   privileges and reapply any revocations made after the backup cutoff.
3. Read each recorded location. Compare byte counts and SHA-256 with
   PostgreSQL, check project history against audit, and verify version order.
   Confirm that the old session fails, a fresh login still lacks revoked
   system access, pending bytes remain inaccessible and the prior ready
   download matches. Reconcile unbound copies before resuming workers.

The background inspector leases one due object every ten seconds per process.
Successful checks are due again in 24 hours, failures in 15 minutes. Monitor
queue age against inventory size. The admin view shows last known results.
Unavailable includes missing, inaccessible or oversized objects. Corrupt
indicates a successful read with a size or digest mismatch. Orphan counts
represent expired reservations, which may never have produced bytes. Audit
records identify affected versions without object names. On a discrepancy,
pause related migration work, restrict affected access, preserve evidence
and escalate to the storage owner. Compare independent backups before
recovery. Do not mark bytes clean manually.

For a failed cutover, pause migration and keep both locations accessible.
If a primary switch alone needs reversal, select the previously validated
backend again. A migration source stays ineligible while a job is unfinished.
Repair and finish the job before switching back and migrating in reverse.
Existing retained objects must verify before reuse. Never revert PostgreSQL
references independently of verified object copies. Record recovery evidence
for #28 and #29. Live provider validation and release ownership are tracked
separately in #42.
