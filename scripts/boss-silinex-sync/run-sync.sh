#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

ENV_FILE="${BOSS_SILINE_SYNC_ENV_FILE:-/etc/new-api/boss-silinex-sync.env}"
if [[ ! -r "$ENV_FILE" ]]; then
  printf 'boss-silinex-sync: 环境文件不可读：%s\n' "$ENV_FILE" >&2
  exit 1
fi

set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a

exec node sync.mjs "$@"
