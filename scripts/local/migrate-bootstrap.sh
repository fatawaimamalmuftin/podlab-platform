#!/usr/bin/env bash
set -Eeuo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
DB_HOST="${PODLAB_DB_HOST:-127.0.0.1}"
DB_PORT="${PODLAB_DB_PORT:-5432}"
DB_NAME="${PODLAB_DB_NAME:-podlab}"
DB_USER="${PODLAB_BOOTSTRAP_DB_USER:-podlab}"

case "$DB_HOST" in
  127.0.0.1|::1|localhost) ;;
  *)
    echo "Refusing non-loopback PostgreSQL host: $DB_HOST" >&2
    exit 1
    ;;
esac

exec psql -X -W \
  -h "$DB_HOST" -p "$DB_PORT" \
  -U "$DB_USER" -d "$DB_NAME" \
  -v ON_ERROR_STOP=1 \
  -f "$ROOT_DIR/scripts/postgres/migrate_all_as_bootstrap.psql"
