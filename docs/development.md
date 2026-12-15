# Local development and verification

## Current baseline

The Go module and private web manifest establish tool versions. The checkout
does not yet contain an application, a migration or installed product
dependencies. Run the [template host setup](../README.md#install) in a trusted
standalone checkout. Review scripts before execution. Keep application services
separate from provider volumes and agent containers.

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
This covers failure propagation and generated drift while product sources
are absent. Host integration starts a separate disposable PostgreSQL instance.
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
database fundamentals. Application integration and browser tests remain open.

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
