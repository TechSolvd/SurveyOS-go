# ADR 0007 · Start with synthetic data

Accepted by the maintainer on 2026-12-15 under A7.

Start with a clean PostgreSQL schema. Only synthetic people, identities,
offices, clients, files and work examples may enter development and tests.
Keep the role and permission catalog separate from test fixtures. No automatic
sample user, legacy account binding, import, synchronization, production
connection or live access link is part of Phase 1.

This prevents accidental disclosure and makes isolation tests repeatable.
It provides no continuity of historical data. Any future migration requires
a separate decision on scope, mapping, access review, reconciliation,
retention, cutover and rollback. See the [synthetic cases](../fixtures.md).
