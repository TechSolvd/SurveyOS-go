# ADR 0004 · Transactions, retries and evidence

**Proposed.** Confirm retry retention, access to audit history and operational
retention before rollout.

Two employees may schedule the same crew or accept different revisions at once.
Use one short pgx transaction per command with scoped reads, explicit locks for
shared invariants, database constraints, conditional versions and an append-only
audit insert. Use principal-scoped request receipts for repeatable creates.
See [concurrency cases](../technical.md) and [data rules](../database.md).

An optimistic check alone cannot serialize competing inserts. A distributed
workflow would require compensating work for operations PostgreSQL can commit
together. Keep remote I/O outside locks. Reconcile private bytes separately
under [ADR 0005](0005-documents.md). This design adds contention and receipt
cleanup. Monitor lock waits, conflicts and retries. Reconsider isolation for a
new invariant if no stable row or constraint can guard it.
