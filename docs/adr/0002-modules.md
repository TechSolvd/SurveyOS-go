# ADR 0002 · Module ownership and read models

Accepted by the maintainer on 2026-12-15 under A1. Transaction and retry
policy is tracked separately under A3.

A project appears in the dashboard, schedule, billing and document workflows.
Parallel editors and write-through summaries could diverge. Give each business
fact one writer as listed in [architecture](../architecture.md). Permit scoped,
read-only SQL joins for cross-module dashboards with explicit output columns.
The owners review query changes. Start with ordinary queries and indexed
predicates. Add a persistent projection only after a representative query plan
demonstrates need and its freshness contract is approved.

Place commands involving multiple writers outside their modules. Give each
command small interfaces for the participating owners and one transaction.
For example, cancellation supersedes open offers through Proposals, archive
checks visits and balances through Planning and Billing, and revocation clears
current duties, task allocations and recents through Work and crew allocations
through Planning. Work owns recent project views even when the dashboard
displays them. This keeps dependencies acyclic and allows each owner to enforce
its rules. Exercise failures between steps to verify rollback.

Calling every module once per row complicates pagination. Asynchronous copies
add consistency and replay requirements. Direct joins couple readers to storage
changes, so CI must exercise projections after migrations, including empty and
forbidden records. Reject package cycles and cross-owner mutations at review.
Revisit if deployment or demonstrated isolation needs change.
