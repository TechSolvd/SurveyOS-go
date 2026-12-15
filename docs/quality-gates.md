# Quality Gates

## Purpose

Define a standardized verification interface for human
developers, AI agents, and CI/CD.

## Foundation checks

Follow the [CI instructions](development.md). Build provisions the tool image,
dependency caches and pinned PostgreSQL image. Verification runs static checks,
application checks, workflow tests and failure probes, host PostgreSQL
integration, offline acceptance and application builds in order. The database
runs in a separate disposable Compose project. Acceptance has a read-only
checkout, no provider volumes and no network. The separate audit step uses
current advisory data. Pull requests also require full-range signature checks.
E1 checks the generated API and SQL, runs migration and HTTP probes with
synthetic employees and runs Playwright on the production web build using
mock responses. See [test boundaries](development.md#e1-integration).

## Required Recipes

Each application must implement the following Just recipes:

| Recipe           | Responsibility                       |
| ---------------- | ------------------------------------ |
| format           | Format source code                   |
| format-check     | Verify source formatting             |
| lint             | Execute static analysis              |
| test             | Execute unit tests                   |
| test-integration | Execute integration tests            |
| test-acceptance  | Execute independent acceptance tests |
| build            | Provision the tool image, dependencies and PostgreSQL |
| verify           | Run deterministic checks through the final application build |
| audit            | Check current dependency advisories |
| verify-signatures | Authenticate the proposed commit range on the trusted host |

## Execution Contract

- Exit code 0 indicates successful execution.
- A non-zero exit code indicates failure.
- Failed verification must not be suppressed.
- Required checks must not be silently skipped.
- Verification commands must be non-interactive.
- Tests must be deterministic and reproducible.
- Verification must not access production services.
- Verification must not modify independent acceptance tests.

## Application verification order

The template builds the development image first to supply the tools for
these checks. Step 6 verifies the application build.

1. Formatting verification.
2. Static analysis.
3. Unit tests.
4. Integration tests.
5. Independent acceptance tests.
6. Build verification.
7. Independent Claude review.
8. CodeRabbit review.

## Review Gates

Automated reviews can be influenced by untrusted repository content.
Apply the [remediation process](../AGENTS.md#defect-investigation-and-remediation)
to all findings together. A passing review cannot authorize a merge.
The human maintainer must inspect the exact revision, validate the evidence
and explicitly approve any merge.

### Merge blockers

- Confirmed critical security vulnerabilities.
- Confirmed major functional defects, including data loss, corruption
  and high-severity failures of security controls such as authorization
  bypass or credential disclosure.
- Violations of approved architectural requirements.
- Failed required tests.
- Failed deterministic quality gates, including required builds.

Classify findings by demonstrated impact. A reviewer label alone cannot
establish a defect. Minor or informational findings, style preferences,
speculative risks and unrelated improvements are advisory. Do not weaken
tests or security controls to obtain approval. An incomplete required check
must be finished before reporting success.

### Claude

- `APPROVED` passes the review when no merge blocker was found.
- `CHANGES_REQUIRED` identifies a confirmed merge blocker.
- `BLOCKED` indicates the independent assessment could not be completed.

### CodeRabbit

Keep automatic incremental reviews enabled and automatic approvals disabled.
GitHub repository permissions and branch rules govern who can merge.
Keep the local major-severity gate and never authorize paid review credits.

A successful review requires:

- Exit code 0.
- A completed review response.
- A passed severity gate.

Exit code 2 indicates blocking findings.

Execution errors, unavailable reviews, and incomplete
responses must not be treated as successful reviews.

### Greptile

Greptile is optional. Evaluate its findings against the same merge criteria.

## Application-Specific Configuration

Map each recipe to the application's existing commands first. The application
owns its tool configuration, coverage policy and thresholds. Document which
checks need services or current vulnerability data and run those in an
appropriate environment. Keep the template acceptance runner offline.

The reusable template does not prescribe programming
languages, application frameworks, or testing frameworks.

Any non-applicable quality gate must be explicitly documented
and approved by the maintainer.
