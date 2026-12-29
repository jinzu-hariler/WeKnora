#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

if [[ $(uname -s) != Linux || $(uname -m) != x86_64 ]]; then
    echo 'This bundle requires a Linux x86_64 Docker host.' >&2
    exit 1
fi
if [[ $(id -u) != 0 ]]; then
    echo 'Run with sudo bash docker/migration/start.sh from the project directory.' >&2
    exit 1
fi
docker info >/dev/null
docker compose version >/dev/null
compose=(docker compose -p weknora-portable -f compose.json)

if [[ ! -e .prepared ]]; then
    if [[ -e runtime || -e .restore-in-progress ]]; then
        echo 'An incomplete restore or existing runtime was found. Preserve it before retrying.' >&2
        exit 1
    fi
    echo 'Verifying the migration bundle...'
    sha256sum --check --quiet SHA256SUMS
    docker image load -i images.tar.gz
    touch .restore-in-progress
    mkdir -p runtime/{postgres,redis,files,auth,node,deps}
    tar --same-owner -xzf backups/runtime.tar.gz -C runtime
    for name in files auth node deps; do
        tar --same-owner -xzf "backups/$name.tar.gz" -C "runtime/$name"
    done
    cp backups/redis.rdb runtime/redis/dump.rdb
    chmod 755 runtime/backend/WeKnora
    chmod 700 private
    chmod 600 private/*.env
    "${compose[@]}" config --quiet
    echo 'Starting the database and restoring the snapshot...'
    "${compose[@]}" up -d --wait --wait-timeout 180 --pull never --no-build postgres
    "${compose[@]}" exec -T postgres pg_restore -U weknora -d weknora --clean --if-exists --no-owner --exit-on-error < backups/postgres.dump
    "${compose[@]}" exec -T postgres psql -X -v ON_ERROR_STOP=1 -U weknora -d weknora < backups/verify-counts.sql
    "${compose[@]}" exec -T postgres psql -X -v ON_ERROR_STOP=1 -U weknora -d weknora -c 'ANALYZE;'
    touch .prepared
    rm .restore-in-progress
fi

echo 'Starting WeKnora...'
"${compose[@]}" up -d --wait --wait-timeout 240 --pull never --no-build
"${compose[@]}" exec -T app curl -fsS --max-time 10 http://localhost:8080/health >/dev/null
curl --noproxy '*' -fsS --retry 10 --retry-delay 2 --retry-connrefused --max-time 10 \
    "http://127.0.0.1:${PORT:-9663}/api/v1/auth/config" >/dev/null
echo "Ready: http://<server-IP>:${PORT:-9663}/login"
echo 'Use bash docker/migration/status.sh to inspect services.'
