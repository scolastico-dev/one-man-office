#!/usr/bin/env bash

set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
compose_file="$repo_root/docker/omo/compose.yml"

model="$(env -u OMO_WORKSPACE -u OMO_USER_DIR docker compose -f "$compose_file" config --format json)"
jq -e --arg root "$repo_root" '.services.docker.volumes[] | select(.type == "bind" and .target == "/workspace" and .source == $root)' \
    <<<"$model" >/dev/null || {
    printf 'compose test failed: DinD does not share the repository workspace with omo\n' >&2
    exit 1
}

jq -e --arg root "$repo_root" '.services.omo.volumes[] | select(.type == "bind" and .target == "/workspace" and .source == $root)' \
    <<<"$model" >/dev/null || {
    printf 'compose test failed: omo default workspace moved with its Compose file\n' >&2
    exit 1
}

jq -e --arg home "$repo_root/docker-data/home" '.services.omo.volumes[] | select(.type == "bind" and .target == "/home/omo" and .source == $home)' \
    <<<"$model" >/dev/null || {
    printf 'compose test failed: omo persisted home moved with its Compose file\n' >&2
    exit 1
}

git -C "$repo_root" check-ignore --quiet docker-data/home || {
    printf 'compose test failed: default persisted home is not ignored by Git\n' >&2
    exit 1
}

relay_model="$(docker compose -f "$repo_root/docker/relay/compose.yml" config --format json)"
relay_context="$(jq -r '.services.relay.build.context' <<<"$relay_model")"
relay_dockerfile="$(jq -r '.services.relay.build.dockerfile' <<<"$relay_model")"
[[ "$relay_context" == "$repo_root" && -f "$relay_context/$relay_dockerfile" ]] || {
    printf 'compose test failed: relay build does not resolve its repository context and Dockerfile\n' >&2
    exit 1
}

printf 'compose tests passed\n'
