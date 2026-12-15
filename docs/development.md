# Local development and verification

## Current baseline

The Go module and private web manifest establish tool versions. The checkout
does not yet contain an application, a migration or installed product
dependencies. Run the [template host setup](../README.md#install) in a trusted
standalone checkout. Review scripts before execution. Keep application services
separate from provider volumes and agent containers.

Run `just -f dev/justfile setup` once before verification and after pin changes.
This provisions runtimes with mise and pulls the pinned database image.
Checks require installed versions and database startup disables image pulls.
Check [stable Go downloads](https://go.dev/dl/) and
[PostgreSQL maintenance releases](https://www.postgresql.org/support/versioning/)
before updating pins. This baseline targets Go 1.27.5, Node 26.14.0, npm 11.21.3
and PostgreSQL 19.0. Keep the manifest versions, recipes and lockfiles aligned.
The root mise and Just files remain protected.

From the repository root on a Linux host with Docker Engine, Compose, jq,
mise and Just, use these commands.

| Command | Scope |
| --- | --- |
| `just -f dev/justfile setup` | Install pinned runtimes and pull PostgreSQL by digest |
| `just -f dev/justfile check` | Check dev recipe formatting, resolved Compose isolation, runtime versions, manifest metadata, runtime manifest regression cases and Go tidy diff |
| `just -f dev/justfile db-up` | Start a disposable, socket-only database using a checkout-specific project |
| `just -f dev/justfile db-shell` | Enter psql inside that container. Use synthetic data only |
| `just -f dev/justfile db-down` | Stop that project. All database state is temporary |
| `just -f dev/justfile test-integration` | Start a separate temporary project, check PostgreSQL version, database, socket-only setup, duplicate rejection and rollback, then tear down |
| `just -f dev/justfile verify` | Run check and the database smoke test followed by the root template verification |

The database has no published port, host mount or application connection.
Use the shell only for disposable experiments. After an interrupted test,
identify the matching test project with `docker compose ls -a` and stop only that
project with `docker compose -f dev/compose.yaml -p PROJECT down` using its actual
name. Do not attach agent or acceptance containers. The smoke test checks
database fundamentals. Application integration and browser tests remain open.

## Commit signatures

SurveyOS-Go requires signed commits for every pull request. Template recovery
validates subjects but cannot guarantee signatures. Keep all signing credentials
and signer sockets outside agent environments. Leave changes pending for
trusted host signing when no approved signer is available. Do not bypass hooks
or signing. Before proposing work, verify every commit on a trusted host with
the repository's approved signer trust configuration and the intended base.
For a branch targeting an up-to-date local main, use this Bash check.

```bash
(
  set -euo pipefail
  commits="$(git rev-list main..HEAD)"
  test -n "$commits"
  while IFS= read -r commit; do
    git verify-commit "$commit"
  done <<< "$commits"
)
```

Confirm each verified signer is authorized. Missing, invalid or untrusted
signatures block delivery. Repeat against the final revision after changes.

## Proposed application gates

Before the first slice, approve the protected host and CI changes together.
Preserve [verification order and failure behavior](quality-gates.md), including
the existing template checks. Acquire supported dependencies through Socket
Firewall, for example `sfw go get` with reviewed module versions and
`sfw npm ci` in web after lockfile creation. Stop on rejection. Pin generators,
linters and browser binaries. Check in lockfiles, verify downloaded inputs
and use local pinned executables in gates. Do not let a test acquire tools.

| Stage | Checks to add once the corresponding source exists |
| --- | --- |
| Format and lint | golangci-lint v2 with gofumpt via `golangci-lint run ./...`, Vite+ `vp check` for integrated Oxfmt, Oxlint and types, OpenAPI validation, sqlc vet |
| Generated contracts | Run pinned oapi-codegen, sqlc and Orval. Fail on changed, missing or untracked outputs and incompatible API changes |
| Unit | `go test -cover ./...` with Testify, `go test -race ./...` on supported runners, `vp test run` with Vitest |
| Integration | Goose fresh and previous-version upgrades, constraints, concurrency, audit, pgx queries and HTTP contract against isolated PostgreSQL 19 on host/CI |
| Browser | Pinned Playwright test runner against a synthetic employee stack isolated from production. Exercise permitted and denied journeys and keyboard interaction |
| Independent acceptance | Claude authors offline suites in the protected runner before implementation. Supply prebuilt local fixtures and binaries without secrets or network. Keep networked integration outside this runner |
| Build | `go build ./...` and `vp build` with locked inputs, then smoke-test artifacts |
| Dependency security | Check Go modules with govulncheck and the npm lock with firewall-mediated npm audit where current advisory data is reachable. Report stale or unavailable evidence separately |

Use [the role workflow](../README.md#daily-workflow) on the committed revision.
Run Claude review and then CodeRabbit with available included reviews. Record
review dispositions against the exact diff, rerun gates after remediation and
obtain independent re-review. Commands above describe planned application
coverage. A passing smoke test cannot satisfy those gates.
