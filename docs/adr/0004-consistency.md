# ADR 0004 · Transactions, retries and evidence

Accepted by the maintainer on 2026-12-15 for E1. Production retention
policies must be determined before rollout. No retention or purge policy
for audit records is implied by the 24-hour command replay window.

Two employees may schedule the same crew or accept different revisions at once.
Use one short pgx transaction per command with scoped reads, explicit locks for
shared invariants, database constraints, conditional versions and an append-only
audit insert. Use principal-scoped request receipts for repeatable creates.
See [concurrency cases](../technical.md) and [data rules](../database.md).

An optimistic check alone cannot serialize competing inserts. A distributed
workflow would require compensating work for operations PostgreSQL can commit
together. Keep remote I/O outside locks. Reconcile private bytes separately
under [ADR 0005](../proposals/0005-documents.md). This design adds contention and receipt
cleanup. Monitor lock waits, conflicts and retries. Reconsider isolation for a
new invariant if no stable row or constraint can guard it.

For E1, scope a role replacement receipt to the acting staff UUID,
operation and random key for 24 hours. Reauthorize the session and office
for every attempt. Compare the target, sorted roles and expected version
on replay. Return only the original result version. Read the current state
separately. Session login consumes a one-use browser challenge. Logout
invalidates one digest permanently. Neither operation can replay a session
secret. They use those lifecycle safeguards instead of a business receipt.

Restrict the runtime to inserting audit records and reading the minimal
auditor projection. Exclude provider tokens, raw identifiers used as
credentials and all request bodies. Audit failed attempts separately after
rollback. Do not let a failed success audit leave a business mutation.
