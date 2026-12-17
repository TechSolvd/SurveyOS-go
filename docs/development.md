# Local development and verification

## Current baseline

The employee workspace, HTTP handlers, Kinde adapter, PostgreSQL views
and the Goose migrations are available for synthetic testing. Run the
[template host setup](../README.md#install) in a trusted
standalone checkout. Review scripts before execution. Keep application services
separate from provider volumes and agent containers.

## E1 integration

`internal/employee.New` composes the built web distribution, generated Chi
handlers, Kinde adapter and PostgreSQL session and command adapters. Pass a trusted HTTPS
origin with an ASCII hostname and no trailing slash, exact issuer, confidential client ID and
secret from server configuration. The callback is the origin followed by
`/auth/callback`. Never include credentials in source, logs or browser assets.
The current adapter requires discovery and endpoints on the configured
issuer host, RS256, a single employee client audience, S256 PKCE and signed
MFA context. Validate these settings in an isolated Kinde tenant before
rollout. See [ADR 0003](adr/0003-identity.md) for migration limits.

The five-minute login challenge is held in one server process. Restarting it
or routing the callback to a different replica requires restarting sign-in.
Use a single process until shared challenge storage is reviewed. Before rollout,
require per-client rate limiting and header limits at the trusted edge. The
application limits each TCP peer before the process-wide backstop. It ignores
forwarded address headers. Requests through a proxy share its allowance of 20
requests per second with a burst of 40 and two login starts per second with a
burst of eight. Confirm proxy capacity before rollout. Count throttled requests at the
edge before they reach audit storage. Alert on growth from anonymous failures,
lock contention, unavailable dependencies and missed failure audits. Use the
request ID and server-defined failure class. Redact callback queries.
The browser can request only a fixed return to the home page.

For a fresh or upgraded synthetic PostgreSQL 19 database, create or reuse a
dedicated runtime login without ownership, inherited roles or elevated
attributes. As schema owner, point Goose and psql at the same database.
Set `GOOSE_DRIVER=postgres` and supply `GOOSE_DBSTRING` through trusted
configuration. From the repository root, substitute your runtime login below.

```sh
goose -dir db/migrations up
psql -X -v ON_ERROR_STOP=1 -v runtime=surveyos_runtime -f db/runtime.sql
```

Apply through migration 00016 and refresh the grants after each upgrade.
Check existing privileges separately. The script grants only selected columns
on several tables and does not remove prior broad grants. The runtime must
have no direct access to `event_history` or read access to `issue_changes.event_id`.
Keep [operator](../db/operator/README.md) and [scanner](../db/scanner.sql)
permissions separate. Check `/ready` before serving traffic.

Build with `go build ./cmd/surveyos` and `npm --prefix web run build`.
Launch `./surveyos` from the root with `web/dist` present. Supply
`SURVEYOS_ORIGIN`, `KINDE_ISSUER`, `KINDE_CLIENT_ID`, `KINDE_CLIENT_SECRET`
and a restricted `SURVEYOS_DATABASE_URL` through trusted configuration.
Use verified TLS for remote PostgreSQL. `SURVEYOS_LISTEN` defaults to
`127.0.0.1:8080`. Forward only that service through the HTTPS edge.
Keep `127.0.0.1:8081/live` and `/ready` private. Expect 204 when healthy
and 503 for unavailable storage or a failed readiness privilege check.
Startup requires discovery, assets and a migrated database. No demo login
is available. Local logout revokes the SurveyOS session only.

Integration tests use separate disposable databases with a deterministic
identity adapter. They exercise TLS, runtime permissions, competing changes,
operator actions and transaction rollback. Confirm production retention,
alerting on failed audit writes, tenant assurance and recovery before rollout.

Use [the browser guide](../web/README.md) for local UI work. The generated
Go and TypeScript bindings come from [OpenAPI](../api/openapi.yaml). Rebuild
the image after dependency changes. The pinned sqlc and oapi-codegen commands
run through `go generate ./...` and the web generator runs through
`npm --prefix web run generate`. Run both in the provisioned development
environment when updating contracts. Commit generated changes with the inputs.

## GitHub Actions and local CI

[Verify](../.github/workflows/verify.yml) runs on pull requests and pushes
to main. The verification job checks the proposed merge on pull requests.
Run the same commands on a Linux host with Git, Docker Compose v2, jq and Just.

```bash
just build
just versions
just verify
just audit
```

Build provisions the pinned tool image and PostgreSQL. Rebuild after tool
or dependency changes. Socket Firewall mediates Go and npm downloads.
The offline runner uses the image caches and a disposable source copy.
It checks the manifests, module consistency, formatting and static analysis.
Go packages activate generation, vet, race tests with coverage and build.
Web files beyond the two manifests require npm scripts named `check`,
`test` and `build`. Use `generate` for web code generation. Generated
outputs must match the checkout, including added and removed files.
The offline install disables lifecycle scripts. Review any dependency
requiring a build step before introducing it.

The runner exercises these gates with a small temporary Go and web project.
This checks failure propagation and generated drift independently of E1. Host integration starts a separate disposable PostgreSQL instance.
Independent acceptance runs offline before the final build. The separate
networked audit service has a read-only checkout and no provider mounts.
It runs govulncheck when Go packages exist and checks npm advisories at high
severity and above. A failed advisory lookup fails the job. Neither job deploys.

Check [stable Go downloads](https://go.dev/dl/) and
[PostgreSQL maintenance releases](https://www.postgresql.org/support/versioning/)
before updating pins. This baseline targets Go 1.27.5, Node 26.14.0, npm 11.21.3
and PostgreSQL 19.0. Keep the manifest versions, recipes and lockfiles aligned.
The root mise and Just files and the dev directory are protected.

For narrower checks on a host with mise, run setup before the host runtime checks.

| Command | Scope |
| --- | --- |
| `just -f dev/justfile setup` | Install pinned runtimes and pull PostgreSQL by digest |
| `just -f dev/justfile check` | Check dev recipe formatting, resolved Compose isolation, runtime versions, manifest metadata, runtime manifest regression cases and Go tidy diff |
| `just -f dev/justfile db-up` | Start a disposable, socket-only database using a checkout-specific project |
| `just -f dev/justfile db-shell` | Enter psql inside that container. Use synthetic data only |
| `just -f dev/justfile db-down` | Stop that project. All database state is temporary |
| `just -f dev/justfile test-integration` | Start a separate temporary project, check PostgreSQL version, database, socket-only setup, duplicate rejection and rollback, then tear down |
| `just -f dev/justfile verify` | Run host checks followed by the complete root verification |

The database has no published port, host mount or application connection.
Use the shell only for disposable experiments. After an interrupted test,
identify the matching test project with `docker compose ls -a` and stop only that
project with `docker compose -f dev/compose.yaml -p PROJECT down` using its actual
name. Do not attach agent or acceptance containers. The smoke test checks
database fundamentals. The integration recipe streams the pinned Goose
binary, migrations, tests and compiled pgx tests to the disposable container.
It exercises fresh installation, two-office access, revocation, concurrent
number allocation and command retries, then rollback and reinstallation.
The independent numbering SQL runs in a rolled-back transaction. TLS tests
use temporary database clones and check staff and coordinator sessions,
task completion, loss of visibility and paging across 151 jobs. The browser tests use intercepted API responses
in offline Chromium at 360 and 1280 pixels. No test contacts a live tenant.

## Commit signatures

SurveyOS-Go requires signed commits for every pull request. Template recovery
validates subjects but cannot guarantee signatures. Keep all signing credentials
and signer sockets outside agent environments. Leave changes pending for
trusted host signing when no approved signer is available. Do not bypass hooks
or signing. Before proposing work, verify every commit on a trusted host with
the repository's approved signer trust configuration and the intended base.
Use a full clone. For a branch targeting main, run the following before pushing.

```bash
git fetch origin main
just verify-signatures "$(git rev-parse origin/main)"
```

The PR signatures job checks every commit reachable from the PR head outside
the base, excluding GitHub's synthetic merge. The repository variable
`SURVEYOS_SSH_SIGNING_KEY` contains the approved public SSH key. Its value
comes from the trusted host signer list. Keep it synchronized when rotating
the signer. Never store private signing material in Actions. The host check
remains mandatory because proposed workflows are themselves subject to review.

Confirm each verified signer is authorized. Missing, invalid or untrusted
signatures block delivery. Repeat against the final revision after changes.

## Remaining application gates

Add product-specific checks alongside each new component.
Preserve [verification order and failure behavior](quality-gates.md), including
the existing template checks. Acquire supported dependencies through Socket
Firewall, for example `sfw go get` with reviewed module versions and
`sfw npm ci` in web. Stop on rejection. Pin generators,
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

## E2 verification notes

- The employee handler supplies the work store to the generated API.
  TestRuntimeWorkspace signs in through TLS using the test identity adapter
  and exercises the same store with the restricted PostgreSQL login. The
  runtime role needs the work grants even if its E1 login already exists.
- Direct jobs enter research at creation. TestProposalJourney exercises
  coordinator-only terms, private evidence and conversion using restricted
  grants. For number conversion the runtime can execute only the
  acceptance wrapper, with no direct edit access to project numbers.
- For number allocation, the statement start instant determines the company
  year. The reservation ledger covers both forms even after conversion.
  Run the independent SQL and concurrent connections through
  `just test-integration`. The stress cases exercise racing first inserts.
  Ordering and uniqueness are enforced by the database under every schedule.
- The command transaction locks the office and relevant staff before checking
  the session and assignment eligibility. Duties are distinct by worker and
  duty. A single employee can have multiple duties. Both task assignee IDs
  and duty IDs are validated before SQL. Contact edits replace optional
  values and clear omitted fields. See TestWorkCommands and
  TestPostgresWorkRevocation for command and revocation coverage.
- Command digests omit request correlation IDs and replay keys. The receipt
  lookup uses the staff member, operation and replay key. After an uncertain
  write, the browser retains the original key and precondition across views
  within the current login. Identical child creates reuse both even after
  the parent version advances. The session has an eight-hour upper bound
  and the browser also stops retrying at eight hours, within the 24-hour
  receipt window. Reloading the page ends this in-memory protection.
  Reconcile an uncertain outcome before creating a new request after reload.
  The server rechecks authority on every replay.
- The committed web/package-lock.json pins @tanstack/react-form 1.33.6 and
  @tanstack/react-table 9.3.1 alongside the manifest. Verification uses
  npm ci from an empty directory and checks generated bindings for drift.

## E3 verification notes

Run `just test-integration` after regenerating the API. The disposable
PostgreSQL runner executes the independent lead SQL from
`tests/acceptance/leads.sh --emit-sql`, checks immutable intake and
attempts, and runs conversion races on separate connections. The race test
holds the lead until both commands are waiting in PostgreSQL. The TLS
journey checks the conversion URL and office command share one receipt.
The tests use isolated synthetic databases. `just test-acceptance` checks
the command envelopes offline. The Chromium suite intercepts HTTP calls
at desktop and mobile widths.


The integration runner exercises a clean installation, including visit and
time races across offices, billing during archive, production links and issue
scope. It resets the disposable database, migrates to version 7, seeds direct
and proposal jobs and a private document, then upgrades to the latest version
and checks their links, checksum, availability and storage location. It resets
and reapplies the full history. Never reset a database with data to retain. See [database upgrades](database.md#upgrading-from-private-documents-to-leads).

### Employee recovery rehearsal

Run `just build` and then `just test-integration`. The normal disposable
PostgreSQL run executes both exercises on synthetic records. Look for
`TestPrivateStorageRecovery` and `TestEmployeeUpgradeRecovery` in the log.

- The [private restore](storage.md#offline-recovery-exercise-and-incident-response)
  seals the database dump and private objects with an ephemeral AES-GCM key.
  It compares row counts and digests in isolation, revokes all sessions,
  reapplies a post-backup staff disable and storage access removal, and
  checks duties, scheduled work, audit continuity and document integrity.
  It measures the snapshot age and recovery through a verified download.
  One deliberately late payment demonstrates the business data loss window.
- The upgrade exercise snapshots a populated version 10 database, injects
  a late failure in migration 16, verifies transactional rollback, retries,
  then runs a down/up cycle with no new business writes. It checks the
  previous release's SQL contract and retained history throughout. Never
  use this destructive test cycle on a deployed database.

The [N07 targets](technical.md#n07--synthetic-performance-and-recovery-targets)
apply only to synthetic tests. Before rollout, establish production targets
and recovery ownership. Rehearse the previous release binary
against a representative upgrade, verify encrypted backup and key recovery
with retained provider objects, and reconcile authoritative revocations
before reopening access. Record elapsed recovery, actual loss, owners and
retention settings. Keep access closed on any mismatch. Live provider
validation, Kinde verification and release authorization remain separate.

### Employee load rehearsal

CI checks both integration and scale code with `go vet`.
Run `just test-scale smoke` to check setup and both request paths. Run
`just test-scale` on a clean checkout after `just build` for the full N07
profile. Allow six minutes plus setup. Keep other heavy work off the host.
Both modes create a new network-disabled PostgreSQL container, load all
migrations and runtime grants, and remove the container on exit. The server,
database and clients share a four-CPU quota and an 8 GiB memory limit
without additional swap. This is a shared-host test. Record the physical
host and any competing load alongside the reported tool versions and Git
revision. Preserve the log including query plans with the release evidence.

Each of 25 synthetic employees has one office and 400 assigned jobs. Two
numbering years supply 10,000 jobs. Each starts with ten historical time
entries. Login uses a synthetic identity provider and real session cookies
over loopback TLS. All employees use one Go server with its standard rate
limits and restricted PostgreSQL role.

After a one-minute warmup, the full profile schedules three requests per
second per employee for five minutes. It checks 18,000 dashboard responses
against each employee's assigned jobs and recorded minutes and 4,500 time
commands against the expected project and version. Every write uses a fresh
key and a distinct interval. Errors or scope mismatches fail the run. The
nearest-rank p95 measures the Go HTTP handler, including authorization and
database work, excluding client pacing and TLS transport. Smoke results
are diagnostic only. Only a complete full run with passing latency and
scope checks counts as N07 performance evidence. A phase fails if its
requests cannot finish within the scheduled window.

After measurement, the runner explains the first observed dashboard page,
totals, personal effort and time overlap queries using the original SQL
and bindings in a read-only transaction. These fresh plans reflect the
post-run dataset. The recorded time interval is now occupied. Timing the
handler separately keeps plan collection outside the latency samples.
