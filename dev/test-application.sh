#!/usr/bin/env bash
# Exercise the application gates with an independent miniature application.
set -euo pipefail
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/web"
cp -R dev "$work/"
jq '{name,private,type,packageManager,engines}' web/package.json >"$work/web/package.json"
npm --prefix "$work/web" install --offline --package-lock-only --ignore-scripts --no-audit --no-fund
awk '/^module |^go / {print $0 "\n"}' go.mod >"$work/go.mod"
(cd "$work" && go mod edit -fmt)
cd "$work"
git init -q
cat >main.go <<'GO'
package main

//go:generate sh -c "echo generated > contract.txt"
func main() {}
GO
cat >main_test.go <<'GO'
package main

import "testing"

func TestMainEntry(t *testing.T) { main() }
GO
echo generated >contract.txt
echo 'export {}' >web/main.js
jq '.scripts = {check:"node --check main.js", test:"node main.js", build:"node main.js"}' \
    web/package.json >web/new.json
mv web/new.json web/package.json
git add .
bash dev/application.sh check
bash dev/application.sh build
expect_failure() {
    if bash dev/application.sh "$1" >"$work.log" 2>&1; then
        echo "Expected failure for $2" >&2
        exit 1
    fi
    grep -Fq "$2" "$work.log" || {
        cat "$work.log" >&2
        exit 1
    }
    rm "$work.log"
}
echo stale >contract.txt
expect_failure check contract.txt
grep -qx stale contract.txt
echo generated >contract.txt
echo 'throw Error("fixture failure")' >web/main.js
expect_failure check 'fixture failure'
expect_failure build 'fixture failure'
