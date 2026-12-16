# ADR 0005 · Private project documents

**Accepted by the maintainer on 2026-12-16 for A4.**

Keep file bytes outside the web root in private storage behind the application.
Use immutable versions, server-generated storage identifiers and database
metadata scoped to the project. Quarantine until verified. Serve through a
permission-checked endpoint. Deny direct links, public paths and customer
visibility. A download authorization event is distinct from successful delivery.

Putting bytes in the database simplifies atomic backups but increases database
restore volume. Direct browser access reduces server traffic but complicates
revocation and evidence of access. The recommended design incurs streaming
cost and requires reconciliation of missing and orphaned objects. Exercise
[restore and scanner failure cases](../technical.md) before release.

PostgreSQL owns access, version history, SHA-256, length and per-version
locations. One primary receives new objects. Keep provider coordinates
immutable and rotate encrypted credentials in place. Explicit system
administrators manage backends at runtime. Office grants alone confer no
storage access. Bind authenticated encryption to each backend with an
external key. Use the AWS SDK for Go v2 through one S3-compatible adapter
(B2 preferred initially, Amazon S3, R2, Vultr, Spaces or compatible HTTPS
endpoints). Use a confined filesystem for development. Validate resolved
addresses at dial time and refuse redirects.

Limit uploads to PDF, PNG and JPEG, initially 25 MiB. Isolate the scanner
and fail closed. Reserve private keys durably before writing. Recheck
integrity before scanning and before delivery. Keep the previous ready
version available. Separate remote calls from short ADR 0004 transactions.
For migration, copy, read back and verify before conditionally switching
one version at a time. Journal progress, bound retries and retain sources.
Block retirement on references and unfinished jobs. Reconcile interrupted
writes separately. See the [operator guide](../storage.md). Provider
validation, retention, holds and disposal remain deployment decisions.
Client sharing and specialized survey formats are outside Phase 1.
