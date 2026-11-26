#!/usr/bin/env bash

set -Eeuo pipefail

image="${1:-omo:container-test}"
container=""
logs_pid=""
runtime_mounts=(--tmpfs /home/omo --tmpfs /workspace --tmpfs /tmp)

cleanup() {
    if [[ -n "$logs_pid" ]]; then
        kill "$logs_pid" 2>/dev/null || true
        wait "$logs_pid" 2>/dev/null || true
    fi
    if [[ -n "$container" ]]; then
        docker rm -fv "$container" >/dev/null 2>&1 || true
    fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

fail() {
    printf 'entrypoint test failed: %s\n' "$*" >&2
    exit 1
}

run_test() {
    docker run --rm "${runtime_mounts[@]}" -e OMO_AGENT_CLIS= "$@"
}

docker image inspect "$image" >/dev/null

unknown_output="$(run_test \
    -e OMO_AGENT_CLIS=' ,future-agent, ' \
    "$image" --help 2>&1)" || fail "unknown agent must not prevent startup"
[[ "$unknown_output" == *'unknown agent CLI "future-agent"; skipping'* ]] ||
    fail "unknown agent warning was not emitted"

init_output="$(run_test --tmpfs /fixture --tmpfs /result \
    -e INIT_SCRIPT_PATH=/fixture/init.sh \
    -e $'INIT_SCRIPT=printf "inline\\n" >> /result/order; cat /result/order' \
    --entrypoint bash "$image" -Eeuo pipefail -c '
        printf '\''#!/usr/bin/env bash\nprintf "path\\n" >> /result/order\n'\'' >/fixture/init.sh
        exec /usr/local/bin/docker-entrypoint --help
    ')"
[[ "$init_output" == $'path\ninline\n'* ]] ||
    fail "path and inline init scripts did not run in order"

set +e
run_test -e INIT_SCRIPT='exit 23' "$image" --help >/dev/null 2>&1
status=$?
set -e
[[ "$status" -eq 23 ]] || fail "init failure returned $status instead of 23"

set +e
# Variables in the fixture are expanded by the container shell.
# shellcheck disable=SC2016
profile_output="$(run_test --tmpfs /target --entrypoint bash "$image" -Eeuo pipefail -c '
    ln -s /target/root-write /home/omo/.bashrc
    set +e
    /usr/local/bin/docker-entrypoint --help
    status=$?
    [[ ! -e /target/root-write ]] || printf "root-followed-profile-symlink\n"
    exit "$status"
' 2>&1)"
status=$?
set -e
[[ "$status" -ne 0 ]] || fail "symlinked user profile was accepted"
[[ "$profile_output" != *'root-followed-profile-symlink'* ]] || fail "root followed a user-home symlink"

set +e
run_test --tmpfs /target --entrypoint bash "$image" -Eeuo pipefail -c '
    mkdir -p /target/nvm
    ln -s /target/nvm /home/omo/.nvm
    exec /usr/local/bin/docker-entrypoint --help
' >/dev/null 2>&1
status=$?
set -e
[[ "$status" -ne 0 ]] || fail "symlinked NVM directory was accepted"

# A home of omo 0.11 or older: without a terminal omo says what it found and
# changes nothing, and the entrypoint gets that far.
set +e
# Variables in the fixture are expanded by the container shell.
# shellcheck disable=SC2016
old_output="$(run_test --entrypoint bash "$image" -Eeuo pipefail -c '
    mkdir -p /home/omo/.local/omo
    printf "trusted_offices: []\n" >/home/omo/.local/omo/config.yaml
    printf "[]\n" >/home/omo/.local/omo/known_plugins.json
    set +e
    /usr/local/bin/docker-entrypoint
    status=$?
    if [[ -f /home/omo/.local/omo/config.yaml && ! -e /home/omo/.local/omo/layout.json ]]; then
        printf "legacy-home-preserved\n"
    fi
    exit "$status"
' 2>&1)"
status=$?
set -e
[[ "$status" -ne 0 ]] || fail "omo started on a home of omo 0.11"
[[ "$old_output" == *'omo found the files of omo 0.11 or older'* && "$old_output" == *'started without a terminal'* ]] ||
    fail "omo did not explain the home of omo 0.11: $old_output"
[[ "$old_output" == *'legacy-home-preserved'* ]] || fail "the home of omo 0.11 was changed"

container="$(run_test -d -e OMO_UID=12345 -e OMO_GID=12345 "$image")"
coproc OMO_LOGS { exec docker logs --follow "$container" 2>&1; }
logs_pid="$OMO_LOGS_PID"
ready=""
while IFS= read -r -t 60 line <&"${OMO_LOGS[0]}"; do
    if [[ "$line" == 'omo: http'* ]]; then
        ready=yes
        break
    fi
done
[[ "$ready" == yes ]] || fail "omo did not announce its listening address"
kill "$logs_pid" 2>/dev/null || true
wait "$logs_pid" 2>/dev/null || true
logs_pid=""
uid="$(docker exec "$container" awk '/^Uid:/ {print $2}' /proc/1/status)"
[[ "$uid" == "12345" ]] || fail "omo did not remain running as the runtime user"
docker exec "$container" su-exec omo bash -lc \
    'command -v node >/dev/null && command -v pnpm >/dev/null && command -v nvm >/dev/null' ||
    fail "Node, pnpm, or NVM is unavailable to the runtime user"
printf 'entrypoint tests passed\n'
