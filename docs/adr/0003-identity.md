# ADR 0003 · Employee identity and scope

Accepted by the maintainer on 2026-12-15 under A2. Kinde is the only
production provider for Phase 1. One firm can operate multiple offices.

## Trust boundary

The browser navigates to the backend for sign-in. Access owns a small
`Provider` interface for the authorization URL and code exchange. Only the
Kinde adapter interprets Kinde metadata, assurance values and signed tokens.
It returns an issuer, subject and verified MFA result. No business module
accepts provider tokens, organization IDs, roles or permissions. A deterministic
test adapter is injected by tests only. There is no runtime switch to bypass MFA.

Use the standard OIDC authorization code flow, S256 PKCE, a fixed HTTPS
callback and browser-bound, expiring, single-use state and nonce. Exchange
the code on the server. Configure mandatory employee MFA in the Kinde tenant
and verify the signed ID token under [N01](../technical.md). Per
[Kinde's authentication claims](https://docs.kinde.com/developer-tools/about/using-kinde-without-an-sdk/),
require `acr` equal to `mfa` or `phr`. A successful login, an email claim,
a list of methods or a tenant setting alone cannot establish assurance.
Reject missing assurance even when the environment lacks support. Verify
the actual tenant, plan, callback, key rotation and MFA enrollment and
recovery behavior with synthetic users before enabling employee traffic.

Resolve an exact, case-sensitive issuer and subject pair to one active local
user UUID. The staff relationship, current memberships, office grants, roles
and permissions are PostgreSQL records. A grant in one office has no effect
elsewhere. Recheck these records on every request. Never match by email,
provision on first login or give administrators implicit business access.
Restrict enrollment, recovery and global disablement to reviewed operators.
No shared recovery accounts or locally stored employee passwords.

Backend sessions use random opaque cookies and server-side revocation.
Keep only the digest in the session store. A provider outage stops new
sign-ins. Existing unexpired sessions still require current local access.
Provider logout and local logout are separate operations. Disable local
access immediately on offboarding, even if the provider is unreachable.
A provider-side account change alone cannot invalidate an opaque local
session without an explicit revocation signal.

## Migration and later clients

Before changing tenant, custom domain or provider, inventory issuer and
subject pairs, including pairwise subject changes under a new client ID.
Verify ownership independently and have reviewed operators bind new pairs
to the same UUIDs. Reject ambiguous links. Never transfer passwords, MFA
secrets, cookies, tokens or entitlements from identity claims. Recovery,
factor enrollment and session portability depend on the new service.
Rehearse discovery, key rollover, MFA, callback and negative cases using
synthetic accounts. Plan a cutover window, revoke old sessions, retire old
bindings and reconcile access and audit continuity. Rollback must restore
only verified bindings and require fresh authentication. A new production
adapter needs separate approval.

Phase 2 must distinguish a client relationship from employment, define a
separate audience and session boundary, and check explicit client access in
PostgreSQL. Even a shared external identity conveys no cross-context rights.
Client enrollment, access tables, routes and public links are outside E1.
