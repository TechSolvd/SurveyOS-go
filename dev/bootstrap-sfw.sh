#!/usr/bin/env bash
# npm:sfw@2.0.6 fetches the binary on first use. Never retry package commands.
set -euo pipefail

# The wrapper restarts interrupted downloads from byte zero.
seconds=${SFW_BOOTSTRAP_SECONDS-180}
if [[ ! $seconds =~ ^[1-9][0-9]{0,2}$ ]] || ((seconds > 300)); then
    echo "SFW_BOOTSTRAP_SECONDS must be an integer from 1 to 300" >&2
    exit 1
fi

for attempt in 1 2 3; do
    if output="$(timeout -k 5s "${seconds}s" sfw --version 2>&1)"; then
        echo "Socket Firewall ready (attempt $attempt)"
        exit 0
    else
        status=$?
    fi

    # The wrapper can include signed download URLs. Emit only known stages.
    case "$output" in
        *'Downloaded file integrity check failed'* | *'Invalid digest in release asset'*)
            echo "Socket Firewall integrity failure" >&2
            exit 1
            ;;
        *'Unable to fetch latest release and no valid cached release found.')
            stage='release discovery'
            ;;
        *'GET '*' failed with 5'[0-9][0-9] | *'GET '*' failed with 408' | *'GET '*' failed with 429')
            stage='binary download'
            ;;
        *'GET '*' failed with '[0-9][0-9][0-9])
            echo "Socket Firewall binary download stopped" >&2
            exit 1
            ;;
        *)
            if [[ $status != 124 ]]; then
                echo "Socket Firewall preflight stopped (exit $status)" >&2
                exit 1
            fi
            stage='timeout'
            ;;
    esac
    echo "Socket Firewall preflight failed ($stage, attempt $attempt of 3)" >&2
    if ((attempt < 3)); then sleep "$((2 * attempt))"; fi
done
exit 1
