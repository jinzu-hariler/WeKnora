#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
backup="${WEKNORA_BACKUP:-../../10.6-20261216-071302}"
action=${1:-up}
compose=(docker compose --env-file /dev/null -p weknora-tree -f common.yml -f 9663.yml)
[[ ! -s .private/models.yml ]] || compose+=(-f .private/models.yml)
remote_data=false
if [[ $action == dev-local ]]; then
    action=dev
elif [[ -e .private/remote-docker ]]; then
    case "$action" in
        up|dev|dev-app|dev-frontend|config|check-remote)
            [[ $action != up ]] || action=dev
            remote_data=true
            WK_DATA_CONTEXT=$(tr -d '\r' < .private/remote-docker)
            [[ $WK_DATA_CONTEXT =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]*$ ]] || { echo "Invalid Docker context" >&2; exit 2; }
            export WK_DATA_CONTEXT
            [[ $(docker context show) == default && -z ${DOCKER_HOST:-} ]] || {
                echo "Keep the local Docker context active for the Go and Vue containers." >&2; exit 1; }
            WK_BRIDGE=$(docker network inspect weknora-tree_default --format '{{(index .IPAM.Config 0).Gateway}}')
            export WK_BRIDGE
            echo "Vue (9663) -> local Go (8080) -> $WK_DATA_CONTEXT (shared live data)"
            if [[ $action == check-remote ]]; then exec python3 remote_data.py check; fi
            if [[ $action == config ]]; then
                "${compose[@]}" -f dev.yml -f remote-data.yml config --quiet
                echo "Remote: postgres, redis, docreader, word-converter, /data/files"
                current=$(docker inspect weknora-tree-app-1 --format '{{index .Config.Labels "weknora.dev.data"}}' 2>/dev/null || true)
                echo "Existing Go container data profile: ${current:-local or not created}"
                exit
            fi
            ;;
        down) "${compose[@]}" stop; exit ;;
    esac
fi
case "$action" in
    down) "${compose[@]}" down --remove-orphans; exit ;;
    ps) "${compose[@]}" ps; exit ;;
    up|prepare|config|build|dev|dev-app|dev-frontend) ;;
    *) echo 'Usage: bash local-tree/run.sh [up|down|ps|config|prepare|build|dev|dev-app|dev-frontend|dev-local|check-remote]' >&2; exit 2 ;;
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
if [[ $action == dev || $action == dev-app || $action == dev-frontend ]]; then
    echo "Waiting for Docker in Ubuntu..."
    for ((i=0; i<30; i++)); do
        if docker info >/dev/null 2>&1; then break; fi
        sleep 1
    done
    if ((i==30)); then echo "Docker did not become ready in WSL." >&2; exit 1; fi
fi
if [[ $action == dev || $action == dev-app ]]; then
    if [[ $remote_data == true ]]; then python3 remote_data.py connect; fi
    binary="$HOME/.cache/weknora-tree-dev/WeKnora"
    before=$(/usr/local/go/bin/go tool buildid "$binary" 2>/dev/null || true)
    bash dev-build.sh
    WEKNORA_DEV_BUILD_ID=$(/usr/local/go/bin/go tool buildid "$binary")
    test -n "$WEKNORA_DEV_BUILD_ID"
    export WEKNORA_DEV_BUILD_ID
    if [[ $before == "$WEKNORA_DEV_BUILD_ID" ]]; then
        echo "Reusing current backend executable."
    else
        echo "Backend build updated."
    fi
    compose+=(-f dev.yml)
    if [[ $remote_data == true ]]; then compose+=(-f remote-data.yml); fi
    echo "Starting dependencies and checking backend health..."
    recreate=()
    if [[ $action == dev-app ]]; then recreate=(--force-recreate); fi
    if ! "${compose[@]}" up -d --wait --wait-timeout 160 --no-build --pull never "${recreate[@]}" app; then
        echo "Backend or dependency failed. Check .\weknora.cmd ps and docker logs weknora-tree-app-1." >&2
        exit 1
    fi
    if [[ $action == dev-app ]]; then exit; fi
fi
if [[ $action == dev || $action == dev-frontend ]]; then
    if [[ $remote_data == true && $action == dev-frontend ]]; then
        if [[ $(docker inspect weknora-tree-app-1 --format '{{index .Config.Labels "weknora.dev.data"}}' 2>/dev/null) != "$WK_DATA_CONTEXT" ]]; then
            echo "Local Go is not yet configured for remote data. Run .\weknora.cmd dev first." >&2
            exit 1
        fi
        python3 remote_data.py check
    fi
    if ! "${compose[@]}" exec -T app curl -fsS --max-time 10 http://localhost:8080/health -o /dev/null; then
        echo "Backend not ready. Run .\weknora.cmd dev to start the full development environment." >&2
        exit 1
    fi
    # Do not let Compose replace the source backend with the packaged one.
    echo "Starting Vite on port 9663..."
    "${compose[@]}" up -d --no-deps --no-build --pull never ui9663
    url=http://127.0.0.1:9663
    for ((i=0; i<30; i++)); do
        if page=$(curl --noproxy '*' -fs --max-time 5 "$url/login") &&
           [[ $page == *"/@vite/client"* && $page == *"/src/main.ts"* ]]; then break; fi
        sleep 1
    done
    if ((i==30)); then echo "Vite did not serve /login. Check docker logs weknora-tree-ui9663-1." >&2; exit 1; fi
    for ((i=0; i<15; i++)); do
        code=$(curl --noproxy '*' -s --max-time 5 -o /dev/null -w '%{http_code}' "$url/api/v1/auth/config" || true)
        if [[ $code == 200 ]]; then break; fi
        sleep 2
    done
    if [[ $code != 200 ]]; then echo "Vite is up but /api/v1/auth/config returned HTTP $code. Check the app and ui9663 logs." >&2; exit 1; fi
    echo "Ready: $url/login"
    if [[ $action == dev-frontend ]]; then exit; fi
    ui=$("${compose[@]}" ps -q ui9663)
    test -n "$ui"
    flock -u 9
    exec 9>&-
    echo "Keep this window open for WSL. To stop the project run .\weknora.cmd down in another window."
    exec docker wait "$ui"
fi
if [[ $action == build ]]; then
    "${compose[@]}" build app
    exit
fi
python3 images.py "$backup"
# The server snapshot predates the document library API and migrations.
if ! docker image inspect weknora-tree/app:main-documents >/dev/null 2>&1; then
    "${compose[@]}" build app
fi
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
mkdir -p ../frontend/node_modules
seed node 9666/node-linux.tar.gz 'tar -xzf - --strip-components=1; test -x bin/node'
seed deps shared/WeKnora.tar.gz 'tar -xzf - --strip-components=3 --exclude="*/node_modules/.vite" WeKnora/frontend/node_modules; test -e vite/bin/vite.js'
if [[ $action == up ]]; then
    "${compose[@]}" up -d --wait --wait-timeout 160 --pull never --no-build --remove-orphans
    url=http://127.0.0.1:9663
    curl --noproxy '*' -fsS --retry 30 --retry-delay 2 --retry-all-errors --max-time 15 \
        "$url/api/v1/auth/config" -o /dev/null
    page=$(curl --noproxy '*' -fsS --retry 4 --retry-delay 2 --retry-all-errors --max-time 45 "$url/login")
    if [[ $page != *"/@vite/client"* || $page != *"/src/main.ts"* ]]; then
        echo "Expected the source frontend on 9663. Check the running containers." >&2
        exit 1
    fi
    echo "$url/login"
fi
