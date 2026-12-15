# ADR 0003 · Staff identity and scope

**Proposed.** Confirm the firm boundary, access matrix, identity provider and
recovery owner before admitting any employee.

Use one firm, with office-scoped grants and additional assignment or self rules.
Require an existing approved workforce OpenID Connect provider with MFA at login
and pre-provisioned issuer/subject bindings. Keep authorization local. Use a
server-side, revocable session and same-origin browser API. See the
[technical controls](../technical.md) for enforcement and tests.

This avoids storing employee passwords or browser API bearer tokens. It makes
new sign-ins dependent on the provider. During an outage fail closed for new
logins and honor only valid unexpired sessions subject to local revocation.
A local password system would need enrollment, MFA, abuse protection and
recovery. A multi-firm service would require revisiting every unique key,
reference, search, file path and backup boundary. Resolve either change before
creating the schema. No legacy identity mapping by email, implicit just-in-time
grants or shared emergency account.
