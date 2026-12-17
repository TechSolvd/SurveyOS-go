#!/usr/bin/env bash
# Run in the offline acceptance container. Never invoke the installed firewall.
set -euo pipefail
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export PATH="$work:$PATH" calls="$work/calls"
cat >"$work/sfw" <<'STUB'
#!/usr/bin/env bash
set -eu
echo "$*" >>"$calls"
echo 'sensitive fixture' >&2
case "$scenario" in
    clean) exit 0 ;;
    transient)
        if [[ $(wc -l <"$calls") == 2 ]]; then exit 0; fi
        reason='Unable to fetch latest release and no valid cached release found.' ;;
    discovery) reason='Unable to fetch latest release and no valid cached release found.' ;;
    408|429|503|403) reason="GET https://fixture.invalid/?sensitive failed with $scenario" ;;
    timeout) exit 124 ;;
    killed) exit 137 ;;
    digest) reason='Downloaded file integrity check failed' ;;
    invalid) reason='Invalid digest in release asset' ;;
    blocked) reason='Policy denied' ;;
esac
echo "[sfw] Failed to prepare firewall binary: $reason"
exit 1
STUB
printf '#!/bin/sh\nexit 0\n' >"$work/sleep"
chmod +x "$work/sfw" "$work/sleep"

check() {
    export scenario="$1"
    local status=0
    : >"$calls"
    bash dev/bootstrap-sfw.sh >"$work/log" 2>&1 || status=$?
    [[ $status == "$2" && $(wc -l <"$calls") == "$3" ]]
    if grep -vxF -- '--version' "$calls" || grep -q sensitive "$work/log"; then exit 1; fi
    grep -Fq "$4" "$work/log"
}
check clean 0 1 ready
check transient 0 2 discovery
check discovery 1 3 discovery
check 408 1 3 download
check 429 1 3 download
check 503 1 3 download
check 403 1 1 download
check timeout 1 3 timeout
check killed 1 1 stopped
check digest 1 1 integrity
check invalid 1 1 integrity
check blocked 1 1 stopped

# Model a transfer taking 60 seconds without sleeping in the offline suite.
cat >"$work/timeout" <<'STUB'
#!/usr/bin/env bash
set -eu
[[ $1 == -k && $2 == 5s && $3 == "${expected}s" ]] || exit 1
((expected >= 60)) || exit 124
shift 3
exec "$@"
STUB
chmod +x "$work/timeout"
unset SFW_BOOTSTRAP_SECONDS
expected=180 check clean 0 1 ready
expected=300 SFW_BOOTSTRAP_SECONDS=300 check clean 0 1 ready
for invalid in 0 -1 301 1m ''; do
    SFW_BOOTSTRAP_SECONDS="$invalid" check clean 1 0 'must be an integer'
done
