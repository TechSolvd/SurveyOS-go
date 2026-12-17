# SurveyOS-Go

SurveyOS-Go is a land surveying operations platform. The employee
[browser workspace](web/README.md) covers clients, intake, follow-up,
proposals, project tasks, private files and scoped dashboards. Direct jobs
start active in research. Proposals start in quote. Both draw from one
company sequence each year. Acceptance changes `P-YY####` to `YY####`
without allocating another number.

Employees can review visits, record actual time, consult survey records and
report issues. Coordinators manage schedules, project stages, holds,
archives, production records and support triage. Billing staff track
invoices, receipts, reversals and balances. Access depends on current
office grants and assignments.

Use the [integration guide](docs/development.md) for synthetic testing.
Before rollout verify Kinde MFA and recovery, storage credentials and privacy,
scanning, retention, monitoring and recovery procedures. Track
[production readiness](https://github.com/TechSolvd/SurveyOS-go/issues/42)
separately from the employee rehearsal.

- Follow [decision management](AGENTS.md#decision-management) and consult
  the [decision register](docs/decisions.md) and
  [dependency-ordered backlog](docs/backlog.md).
- Trace [legacy findings](docs/legacy.md) to [employee workflows](docs/functional.md)
  and [technical acceptance criteria](docs/technical.md).
- Review [architecture and module ownership](docs/architecture.md),
  [database rules](docs/database.md) and [DBML](docs/surveyos.dbml).
- Use [application development](docs/development.md) alongside the
  [quality gates](docs/quality-gates.md) and
  [accepted agent isolation model](docs/adr/0001-local-development.md).

**SurveyOS-Go requires signed commits for all pull requests.** Configure a
trusted host signer in addition to the template Git author and hooks. Keep
signing credentials outside agent environments. Template recovery validates
commit subjects but cannot guarantee signatures. Run `git verify-commit` for
each proposed commit on the trusted host as described in the
[development guide](docs/development.md). If signing or verification is
unavailable, leave work pending. Never bypass signing.

Follow [issue-driven delivery](AGENTS.md#issue-driven-delivery). Keep
progress on the assigned branch, issue and Project. Open a PR only for
complete, authorized issue scope and use a closing keyword for each issue
it delivers. Continue independent work while awaiting merge.

## Continuous integration

[Verify](.github/workflows/verify.yml) runs on pull requests and main.
Run `just build`, `just versions`, `just verify` and `just audit` locally.
Before publishing, fetch the base and check the full proposed range with
`just verify-signatures "$(git rev-parse origin/main)"`. See the
[CI guide](docs/development.md) for provisioning and application checks.

## AI-assisted development template

Use one local checkout and one development image. Claude Code writes independent
acceptance tests, Codex implements changes with native subagents, and Claude
and CodeRabbit review the result. Just launches each role on demand and removes
the container when it exits. No agent daemon or Docker socket is needed.

## Install

Use a trusted, standalone, non-sparse Git clone on Linux with Docker Engine and Compose v2
or newer, Bash, Git, jq, Just 1.59.0 and the Dev Containers CLI. Configure a Git
author in the clone. If you already use mise and Socket Firewall, you can run
`mise exec just@1.59.0 -- just init` or install the Dev Containers CLI with
`sfw npm install --global @devcontainers/cli` in your managed Node environment.
Only `just dev` and `just shell` need that CLI.

Review the Dockerfile, project tool configuration, recipes and hooks first.
Keep credentials, private keys, sensitive .env files and credential-bearing
Git URLs out of the checkout, including ignored files. Several roles can read it.
Use a separate clean clone for work that has local secrets or nested clones.

```sh
just init          # enable local hooks, build, ensure volumes, print versions
just auth-status   # check existing logins
```

The development image runs `sfw --version` before the first protected install.
The pinned wrapper hides the cause of cold release discovery failures.
The image logs the stage without printing download URLs and allows up to
three attempts for discovery failures, transient HTTP download errors and
timeouts that exit with status 124. A forced kill or integrity failure
stops the build immediately. Package commands run once through Socket Firewall.

Each attempt has 180 seconds by default. Partial downloads restart from
zero. On a slower link, use the Docker build argument
`--build-arg SFW_BOOTSTRAP_SECONDS=300` when building the development
image. The accepted range is 1–300 whole seconds per attempt.

Run only the missing sign-ins. Follow each CLI's browser or device instructions
in your own terminal. Never paste login codes or tokens into agent prompts.

```sh
just login-codex
just login-claude
just login-coderabbit
just auth-status
just review-usage
```

CodeRabbit login uses Docker's default bridge and mounts only the CodeRabbit
volume. Open the login URL in your browser. If sign-in does not finish
automatically, paste the fallback token or callback URL only into the
waiting login terminal. Treat both as secrets.

External Docker volumes `agentic-codex`, `agentic-claude` and
`agentic-coderabbit` survive rebuilds and are shared across trusted clones
on this Docker engine. Each role sees only its provider's state. The development
shell has none. Local CLIs contact their providers and may transmit source
and prompts. Check your organization's policy before use. No extra server
is required. GitHub Actions runs separately when enabled on GitHub.

### Upgrading an existing login

Each agent command checks only its own login volume before mounting it.
Building the image and opening the development shell require no login checks.
Use `just check-volumes` to inspect all providers or `just check-volumes claude`
to check one. These read-only, offline checks confirm that the image runs as
your host UID and check ownership of each nonempty volume.

If a check fails, verify `docker context show` and `id -u`. Use the original
owner's account and Docker context to keep using that login. For an authorized
UID migration, stop all users of the affected volume, take a protected backup
and have the owner migrate only entries belonging to the old UID, preserving
private modes and symlinks. Run `just build` as the new owner, then recheck
the affected provider before using its login.
Rebuilding and signing in again cannot repair existing file ownership.

## Daily workflow

Run from the host. Start with a committed specification or an explicit task
and acceptance criteria. Replace the example paths with your project's.

```sh
git switch -c feat/export-report
just accept 'Cover the export contract in docs/export.md, including empty input.'
git diff
git -c core.fsmonitor=false status --ignore-submodules=all --short
# Inspect the new tests and confirm expected failures before committing them.
git add tests/acceptance
git commit -m 'test(export): cover the export contract'
just implement 'Implement docs/export.md. Delegate independent work and run applicable unit tests.'
just verify
just review main
just rabbit main
```

`just accept` returns a nonzero status when the suite fails. Check the output
to distinguish expected failures from authoring or infrastructure errors.
Run `just verify`, `just test` and `just test-acceptance` on the host after
`just init`. Tests use the offline, read-only acceptance service. The host runs PostgreSQL integration separately.
Inside Codex, run project unit checks only. The host runs final verification
after Codex exits. Start acceptance authoring, implementation and review with
a clean checkout. Commit or stash all tracked edits, including unstaged changes.
Include untracked work with `git stash push -u` or move it outside the checkout.
Ignored files in protected paths and Git index
flags that hide changes (`assume-unchanged`, `skip-worktree`) block authoring,
implementation and review. Inspect flagged files with `git ls-files -v` before clearing flags.
Fetch the intended base before implementation. The review commands resolve
`main` or `origin/main` to a merge-base commit. For other branches, record
the full commit ID before implementation and pass that ID to the review recipes.
They reject short hashes, other mutable refs, revision expressions
and empty comparisons. Claude reads the committed diff and checkout.
CodeRabbit receives the commit ID and applies its major
severity gate. Check `just review-usage` first. To prevent paid overages,
set [review continuation](https://docs.coderabbit.ai/changelog) to Off or
On demand in CodeRabbit and never approve credit use. The CLI recipe does
not request credits, but Automatic continuation can bill overages.
A missing review, quota error or incomplete result blocks completion. Follow the
[quality gates](docs/quality-gates.md) for dispositions and remediation.
Group findings by cause and apply the [remediation process](AGENTS.md#defect-investigation-and-remediation)
before delegating a fix. Reverify the affected paths and the final revision.
The CodeRabbit GitHub app reviews non-draft PRs and subsequent pushes with
the chill profile. Findings below major are advisory for automatic approval. The template disables automatic guideline
discovery so a PR cannot add review policy through a new instruction file.
The local CLI receives `AGENTS.md` and the quality contract explicitly.
Run the local reviews on the final revision before requesting a push.
An incomplete local review must be reported and retried before delivery.
The maintainer must inspect the revision and authorize any push or merge.
Automated verdicts can be influenced by the content being reviewed.
The hooks check branch names and commit subjects. Use conventional subjects
for merge commits. Use `git revert --no-commit <ref>` followed by
`git commit -m 'revert: describe the change'` for reverts.

### Optional Greptile review

If your team uses [Greptile CLI](https://www.greptile.com/docs/code-review/greptile-cli),
sign in on the host with `greptile login`. Run `greptile config --json` to inspect
the effective settings. Before opening a PR, use `just greptile main` from a
clean checkout. This uses the agent mode of the host CLI and sends committed
changes to Greptile. It does not open a PR. The repository requests critical
logic feedback and supplies the engineering standards as context. Neither
`just init` nor verification requires Greptile or its credentials.

### Recovery

Before upgrading, finish any interrupted run with the previous template.
Codex works in a temporary, independent clone of the committed task branch.
It cannot see local edits, ignored files, stashes or other branches during
implementation. Commit all intended work on that branch before Codex exits.
Recovery fast-forwards the clean operator checkout without overwriting
ignored files. It removes the temporary clone on success, including ignored
build artifacts, private stashes, tags and other branches.

The host saves the original identities, branch, commit, main refs, shallow
boundaries and policy fingerprints outside the checkout. Keep the same host
account, filesystem and `XDG_STATE_HOME`. Avoid concurrent edits, fetches or
branch switches. Save the absolute marker path with
`just --evaluate CODEX_BASELINE` before starting. A same-filesystem rename
preserves it.

If interrupted, wait for Codex to exit. Inspect the host-owned marker and
pending work. Use only a trusted marker from this run. If the original
checkout is suspect, set `marker` to the saved absolute path in a trusted
replacement clone instead. Run this block together from the trusted root.
Stop if any check fails. Never load the task's recipes, hooks or nested repos.

```bash
marker="${marker:-$(just --evaluate CODEX_BASELINE)}"
(
  set -eu
  cat "$marker"
  before="$(sed -n '2p' "$marker")"
  store="$(sed -n '5p' "$marker")"
  [[ "$store" =~ ^task\.[[:alnum:]]{8}$ ]]
  task="$(dirname "$marker")/$store"
  [[ -d "$task/.git" && ! -L "$task" && ! -L "$task/.git" ]]
  just --justfile "$PWD/justfile" --working-directory "$task" _check-memory
  git -C "$task" --no-pager --no-replace-objects log --oneline "$before..HEAD"
  git -C "$task" --no-pager --no-replace-objects diff --no-ext-diff --no-textconv "$before" HEAD
  git -C "$task" -c core.fsmonitor=false status --ignore-submodules=all --short
)
```

Inspect unexpected changes and preserve unfinished work before continuing.
Resolve pending edits in their respective checkouts. Run `just recover` in
the original, then `just verify`. If a fetch moved a base, preserve its new tip
on another branch before restoring the recorded ref with
`git update-ref <full-ref> <saved-id> <current-id>`. Fetch again after recovery.

#### If the original checkout or Git directory was replaced

Keep the original checkout, marker and temporary clone until the transfer is
verified. Never edit the marker or run commands from a suspect checkout.
In a fresh trusted clone or verified backup containing the starting commit,
check out the branch on line one of the marker at the commit on line two. Reproduce the recorded
local and remote main refs (including absent refs) and shallow boundaries.
Stop if you cannot establish that baseline.

```bash
# In the clean trusted clone, using the original absolute marker path
before="$(sed -n '2p' "$marker")"
just hooks build && just recover "$marker" && just verify &&
  git log --oneline "$before..HEAD" &&
  git diff --no-ext-diff --no-textconv "$before" HEAD
```

Both paths compare the saved base and policy snapshots, check the protected
diff and each incoming commit message, and require fast-forward ancestry.
Transfer leaves the original evidence intact. Compare the resulting tip and
diff with the inspected task. After verification, use the trusted clone
going forward and archive the original checkout with its entire state
directory (marker and task clone). Never clear a marker to resume work
in a checkout that failed identity checks.

Use `just` to list commands. `just shell` opens the optional persistent Dev
Container. `just stop` removes that development environment. Run roles in
sequence so they see a stable checkout. Codex may create isolated Git worktrees
inside its own container for parallel work and must integrate results before
it exits. Create worktrees outside the checkout, for example under `/tmp`.
Keep nested repositories and initialized submodules outside the agent
checkout. Recovery rejects changes to gitlinks and submodule configuration.
Untracked reviewer instructions also block recovery and review, including
inside ignored directories. Changes outside the mounted workspace are ephemeral.

## Integrate into an application

1. For a new project, start from the template and make an initial commit.
   For an existing project such as Atlas-go, create a branch and merge in
   `.gitattributes`, `.devcontainer/`, `.codex/`, `.claude/`, `.greptile/`, `.coderabbit.yaml`, `.githooks/`,
   `AGENTS.md`, `CLAUDE.md`, the Just recipes, workflow, tests (including `tests/workflow.sh`), ignore
   rules, `docs/adr/` and quality contract. Preserve existing hooks, instructions, CI,
   application Compose files and lockfiles. `just hooks` sets the repository's
   hooks path to `.githooks`. Reconcile any existing hook manager first.
2. Pin application runtimes and package managers in `mise.toml`, for example
   Go for a Go application. Run `just init` after changes. The image build also receives the Go and web dependency manifests and lockfiles.
   Python is optional. When needed use `uv python install <version>` and
   `mise sync python --uv`. Acquire dependencies through Socket Firewall
   where supported, for example `sfw npm ci` or `sfw uv sync --locked`.
   Stop on a firewall block. The image bootstraps sfw through mise.
3. The suite runs `tests/acceptance/*.sh` with Bash and stops on failure.
   Ignored scripts are rejected. New, unignored tests can run before commit. If the application uses
   another location, update both Compose mounts, Claude permissions and
   instructions, and the test recipe together. Put language-specific checks
   in the [application recipes](docs/quality-gates.md). Include them in
   `just verify` and provision the same tools in CI. This template itself
   checks the [template tooling](#quality-tools), Git hooks and recovery. `just build`
   checks both Codex mount modes, network isolation and UID synchronization before building the image. CI also smoke-tests the CLIs.
4. Keep application services in the application's own Compose project.
   Start them from the host with its existing commands or `docker compose up -d`.
   For access by service name, attach the relevant development services to
   the application's external development network in `.devcontainer/compose.yaml`.
   Use test data only. Run Docker-dependent checks on the host or CI runner.
   Stop application services separately with the application's own commands.

## Quality tools

Run `just format` to format the Justfile and shell scripts. Inspect changes
before committing. `just verify` checks formatting, runs ShellCheck on hooks
and test scripts, Hadolint on the development image, and actionlint and
offline zizmor on GitHub Actions. It checks that each template JSON
configuration contains one object. It also runs the [application checks](docs/development.md),
PostgreSQL integration, offline acceptance and final application builds.
CI uses the same image and commands.
Pin tools in `mise.toml` and rebuild after version changes.

Inspect and reuse the application's existing tools and CI first. The project
owns its configuration and thresholds. The shared image includes Go, govulncheck and Node.
The following recommendations cover additional tooling.

### Go applications (including Atlas-go)

With [golangci-lint v2](https://golangci-lint.run/docs/configuration/cli/),
enable `gofumpt` under `formatters.enable` in the application configuration.
Use `golangci-lint fmt` to apply formatting
and `golangci-lint run ./...` to check formatting and analyze code in CI.
Keep one formatter configuration. Compare enabled linters with the
[engineering standards](AGENTS.md#application-quality) before adding checks.

Use `go test -cover ./...` for tests and coverage, `go test -race ./...` on
supported runners and `go build ./...` for build verification. Run
`govulncheck ./...` with access to current vulnerability data. Adapt package
paths and build targets to the application's modules.

### Other application stacks

| Stack | Formatting and analysis | Tests | Dependency security |
| --- | --- | --- | --- |
| Python | Ruff format and check | pytest via uv | pip-audit |
| TypeScript | Prettier, ESLint, tsc --noEmit | Project test runner | Package manager audit |
| Rust | cargo fmt, cargo clippy | cargo test | cargo audit |

## Boundaries and troubleshooting

- The containers run as a non-root user with all capabilities dropped and
  privilege escalation disabled. Codex runs without an inner sandbox inside
  this container because nested namespace creation can fail under Docker.
  Never copy that invocation onto the host. It can write only its temporary clone and
  provider state on mounted storage. The Codex mount protects .git/config, hooks, .gitattributes,
  justfile, mise.toml, dev/ and tool configuration. Commit changes to these and
  acceptance tests before implementation. Check host-executable files before running
  them on the host. Containers use only the project mise.toml and global
  tools. Keep CLAUDE.local.md outside this checkout. Codex cannot edit the
  mounted reviewer instructions, review policy, quality contract, ADRs or
  GitHub workflows.
- Claude can write only the acceptance directory in the checkout.
  Both Claude roles disable automatic memory and have no shell tools. After it exits, `just accept` runs the suite
  in a fresh acceptance container with read-only source, no provider
  volumes and only loopback networking. Codex sees the acceptance directory read-only.
  Both reviewers have read-only checkout mounts. Claude denies
  unlisted tool operations without prompting. A denied operation or missing
  test output needs investigation even when a CLI exits successfully.
- For stale tooling or a missing image, run `just stop`, `just init` and
  `just versions`. Run `just validate` for Compose errors. Direct Dev Container launch synchronizes the shell UID on Linux. Rebuild
  the agent image with `just build` after a UID change. Use a normal clone
  with a .git directory since linked host worktrees reference outside paths.
- For authentication failures check the active Docker context,
  `just check-volumes` and `just auth-status`. Reauthenticate only the affected provider.
  Never delete volumes to repair a login. If CodeRabbit has no included
  reviews left, wait for reset. Never authorize paid review credits.
