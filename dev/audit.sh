#!/usr/bin/env bash
set -euo pipefail
export GOPROXY=off GOTOOLCHAIN=local
packages="$(go list ./...)"
if [[ -n "$packages" ]]; then
    mise exec -- govulncheck ./...
else
    echo 'No Go packages for govulncheck yet'
fi
cd web
sfw npm audit --audit-level=high --ignore-scripts
