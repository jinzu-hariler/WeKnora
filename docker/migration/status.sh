#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
docker compose -p weknora-portable -f compose.json ps -a
