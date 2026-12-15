# ADR 0005 · Private project documents

**Proposed.** Storage location, scanner, limits, permitted types and retention
need approval before upload.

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
