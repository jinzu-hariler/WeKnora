#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
backup="${WEKNORA_BACKUP:-../../10.6-20261216-071302}"
action=${1:-up}
compose=(docker compose --env-file /dev/null -p weknora-tree -f common.yml)
for port in 9663 9666; do
    if [[ -f $port.yml ]]; then compose+=(-f "$port.yml"); fi
done
if [[ -f backend-dev.yml && ! -f 9663.yml ]]; then compose+=(-f backend-dev.yml); fi
case "$action" in
    down) "${compose[@]}" down --remove-orphans; exit ;;
    ps) "${compose[@]}" ps; exit ;;
    up|prepare|config) ;;
    *) echo 'Usage: bash local-tree/run.sh [up|down|ps|config|prepare]' >&2; exit 2 ;;
esac
umask 077
mkdir -p .private
if [[ ! -s .private/app.env ]]; then
    python3 - "$backup/docker/containers.json" <<'PY'
import json, pathlib, sys, secrets
containers = json.loads(pathlib.Path(sys.argv[1]).read_text())
app = next(c for c in containers if c['Name'] == '/WeKnora-app')
env = dict(e.split('=', 1) for e in app['Config']['Env'])
# Only the restored database password is needed from the original environment.
password = env['DB_PASSWORD']
assert password and not any(ch in password for ch in '\r\n')
pathlib.Path('.private/app.env').write_text(
    'DB_PASSWORD=' + password + '\nJWT_SECRET=' + secrets.token_hex(32) + '\n')
PY
fi
if [[ $action == config ]]; then "${compose[@]}" config --services; exit; fi
exec 9> .private/setup.lock
flock -n 9 || { echo "Another setup is running" >&2; exit 1; }
python3 images.py "$backup"
seed() {
    local name=weknora-tree-$1 archive=$2 cmd=$3
    if docker volume inspect "$name" >/dev/null 2>&1; then
        [[ $(docker volume inspect -f '{{index .Labels "weknora.snapshot"}}' "$name") == 1216 ]] || {
            echo "Unrecognized volume $name" >&2; exit 1; }
        if docker run --network none --rm -v "$name:/seed:ro" weknora-tree/go:snapshot-1216 test -e /seed/.tree-initialized; then return; fi
        echo "Incomplete volume $name. Inspect it before retrying." >&2
        exit 1
    fi
    test -s "$backup/$archive"
    docker volume create --label weknora.snapshot=1216 "$name" >/dev/null
    echo "Restoring $name..."
    docker run -i --network none --rm -v "$name:/seed" -w /seed weknora-tree/go:snapshot-1216 \
        bash -ec "$cmd; touch .tree-initialized" < "$backup/$archive"
}
seed pg 9663/pgdata-pg17.tar.gz 'tar -xzf -; test -s PG_VERSION; chown -R 999:999 .; chmod 700 .'
seed files 9663/data-files.tar.gz 'tar -xzf -'
seed auth 9663/docreader-auth.tar.gz 'tar -xzf -; test -s token'
if [[ -f backend-dev.yml && ! -f 9663.yml ]]; then
    seed devruntime 9666/backend-runtime.tar.gz 'tar -xzf -; test -x tmp/weknora-dev-server'
fi
if [[ -e 9666.yml ]]; then
    mkdir -p ../frontend/node_modules
    seed node 9666/node-linux.tar.gz 'tar -xzf - --strip-components=1; test -x bin/node'
    seed deps shared/WeKnora.tar.gz 'tar -xzf - --strip-components=3 --exclude="*/node_modules/.vite" WeKnora/frontend/node_modules; test -e vite/bin/vite.js'
fi
if [[ $action == up ]]; then
    "${compose[@]}" up -d --wait --wait-timeout 160 --pull never --no-build --remove-orphans
    for port in 9663 9666; do
        if [[ -f $port.yml ]]; then
            curl --noproxy '*' -fsS --retry 30 --retry-delay 2 --retry-all-errors --max-time 15 \
                "http://127.0.0.1:$port/api/v1/auth/config" -o /dev/null
            curl --noproxy '*' -fsS --retry 4 --retry-delay 2 --retry-all-errors --max-time 45 \
                "http://127.0.0.1:$port/login" -o /dev/null
            echo "http://127.0.0.1:$port/login"
        fi
    done
fi
