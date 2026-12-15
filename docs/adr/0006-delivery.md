# ADR 0006 · Browser and HTTP contract

Accepted by the maintainer on 2026-12-15 under A1. Deploy API support
before clients send a new optional request field. During rollback, disable
new client behavior before withdrawing API support.

Ship the employee SPA and API under one origin and one release identifier.
Describe the JSON API in versioned OpenAPI with stable operation IDs and
allowlisted request and response fields. Generate both edges, commit the
outputs and reject drift after clean regeneration with pinned tools. Review
the contract diff alongside the generated diff. Keep compatibility with
cached clients across a rolling release. Add optional fields first. Removing
or changing required semantics needs a version transition and migration plan.

Separate frontend releases and manually synchronized clients increase the
number of compatibility combinations. One release trades independent rollout
for simpler session management. Publish immutable hashed assets and revalidate
the HTML shell on navigation. Keep prior assets through the rollback window.
Reassess before any non-employee client uses the API.
