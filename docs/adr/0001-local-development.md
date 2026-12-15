# Local development and agent isolation

Accepted by maintainer direction on 2026-12-13. This supersedes the retired
configuration module specification 0001.

The maintainer chose a reusable environment with native agent functionality
and no orchestration application. Separate long-lived agent clones drifted
to different revisions and required manual setup.

Use a single trusted checkout, one image and short-lived role containers.
Run roles sequentially. Share the source revision while keeping provider
state separate. Docker enforces the workspace mounts and supplies the Linux
isolation boundary because nested user namespaces are unavailable on some
hosts. The host controls Docker and runs the final checks.

This permits local Git commits and temporary worktrees. It requires trust
in the checkout, review of host-executable files, and a secret-free working
directory. Use a separate clone for each concurrent task or trust domain.
