#!/usr/bin/env bash
set -euo pipefail

check_manifest() {
    local expected="$1" actual=0
    jq -se --arg node 26.0.0 --arg npm 11.0.0 -f runtime.jq <<<"$2" >/dev/null || actual=$?
    if [[ "$actual" != "$expected" ]]; then
        echo "Expected jq exit $expected, got $actual for $2" >&2
        exit 1
    fi
}

check_manifest 0 '{"private":true,"engines":{"node":"26.0.0"},"packageManager":"npm@11.0.0"}'
check_manifest 1 '{"private":true,"engines":{"node":"26.0.0"},"packageManager":"11.0.0"}'
check_manifest 1 '{"private":true,"engines":{"node":"26.0.0"},"packageManager":"pnpm@11.0.0"}'
check_manifest 1 '{"private":true,"engines":{"node":"26.0.0"},"packageManager":"npm@11.0.1"}'
check_manifest 1 '{"private":false,"engines":{"node":"26.0.0"},"packageManager":"npm@11.0.0"}'
check_manifest 1 '{"private":true,"engines":{"node":"26.0.1"},"packageManager":"npm@11.0.0"}'
check_manifest 1 '{"private":false} {"private":true,"engines":{"node":"26.0.0"},"packageManager":"npm@11.0.0"}'
check_manifest 1 ''
