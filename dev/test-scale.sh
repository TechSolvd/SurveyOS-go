#!/usr/bin/env bash
set -euo pipefail
case "$1" in
    full) smoke=0 ;;
    smoke) smoke=1 ;;
    *)
        echo 'Use just test-scale [full|smoke]' >&2
        exit 1
        ;;
esac

project="surveyos-scale-$(cat /proc/sys/kernel/random/uuid)"
compose=(docker compose -p "$project" -f dev/compose.yaml -f dev/scale.yaml)
"${compose[@]}" config --format json | jq -e '
    .services.db | .network_mode == "none" and (.ports == null) and
    (.volumes == null) and (.tmpfs == ["/var/lib/postgresql"])' >/dev/null
revision="$(git rev-parse HEAD)"
if [[ $smoke == 0 ]]; then just _clean-files; fi
echo "mode=$1 revision=$revision"
echo "Host kernel=$(uname -r) logical_cpus=$(nproc)"
LC_ALL=C lscpu | grep '^Model name:'
echo 'Shared quota 4 CPUs, 8 GiB including PostgreSQL and clients'
docker version --format 'Docker version {{.Server.Version}}'
docker compose version
trap '"${compose[@]}" down || exit 1' EXIT
"${compose[@]}" up --pull never -d --wait db
docker inspect "$("${compose[@]}" ps -q db)" | jq -e '
    .[0].HostConfig | .NanoCpus == 4000000000 and .Memory == 8589934592 and
    .MemorySwap == .Memory and .NetworkMode == "none"' >/dev/null
just _scale-archive | "${compose[@]}" exec -T --user postgres -e SURVEYOS_SCALE_SMOKE="$smoke" db bash -ec '
    mkdir -m 700 /tmp/rehearsal
    cd /tmp/rehearsal
    tar -xf -
    export GOOSE_DRIVER=postgres GOOSE_DBSTRING="host=/var/run/postgresql user=postgres dbname=surveyos sslmode=disable"
    postgres --version
    ./goose -version
    ./goose -dir migrations up
    ./scale.test -test.list="^TestEmployeeScale$" | grep -Fx TestEmployeeScale
    ./scale.test -test.v -test.timeout=15m -test.run="^TestEmployeeScale$"
'
if [[ $smoke == 0 ]]; then
    just _clean-files
    [[ $(git rev-parse HEAD) == "$revision" ]] || {
        echo 'Revision changed during measurement' >&2
        exit 1
    }
fi
