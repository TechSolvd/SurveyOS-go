#!/usr/bin/env bash
# Runs only in the offline runner. Keep installation and build output disposable.
set -euo pipefail
export GOPROXY=off GOTOOLCHAIN=local npm_config_offline=true
stage="${1:?expected check or build}"
if [[ "$stage" == check ]]; then
    just -f dev/justfile runtime
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/source"
git ls-files -z --cached --others --exclude-standard |
    while IFS= read -r -d '' path; do
        if [[ -e "$path" || -L "$path" ]]; then printf '%s\0' "$path"; fi
    done |
    tar --null --no-recursion -T - -cf - | tar -C "$work/source" -xf -
cd "$work/source"
packages="$(go list ./...)"
web_source="$(find web -type f ! -name package.json ! -name package-lock.json -print -quit)"
if [[ "$stage" == check ]]; then
    if [[ -z "$packages" ]]; then echo 'No Go packages for generation, vet or tests'; fi
    if [[ -z "$web_source" ]]; then echo 'Only web manifests present, no web checks or tests yet'; fi
    go mod verify
    if [[ -f sqlc.yaml ]]; then sqlc vet; fi
    unformatted="$(gofmt -l .)"
    if [[ -n "$unformatted" ]]; then
        printf 'Run gofmt on:\n%s\n' "$unformatted" >&2
        exit 1
    fi
    cp -R . "$work/before"
fi
npm --prefix web ci --ignore-scripts --no-audit --no-fund
if [[ "$stage" == check ]]; then
    if [[ -n "$packages" ]]; then go generate ./...; fi
    if jq -e '.scripts.generate != null' web/package.json >/dev/null; then
        npm --prefix web run generate
    fi
    diff -qr --exclude=node_modules "$work/before" .
    if [[ -n "$packages" ]]; then go vet -tags=integration,scale ./...; fi
    if [[ -n "$web_source" ]]; then npm --prefix web run check; fi
    if [[ -n "$packages" ]]; then go test -race -cover ./...; fi
    if [[ -n "$web_source" ]]; then npm --prefix web test; fi
elif [[ "$stage" == build ]]; then
    if [[ -n "$packages" ]]; then go build ./...; else echo 'No Go packages to build yet'; fi
    if [[ -n "$web_source" ]]; then
        npm --prefix web run build
        if [[ -d web/browser ]]; then npm --prefix web run test:browser; fi
    else
        echo 'Only web manifests present'
    fi
else
    exit 2
fi
