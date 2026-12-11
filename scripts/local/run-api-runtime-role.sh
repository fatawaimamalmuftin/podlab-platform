#!/usr/bin/env bash
set -Eeuo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/podlab"
DB_FILE="$CONFIG_DIR/runtime-db-password"
JWT_FILE="$CONFIG_DIR/jwt-secret"
REDIS_URL_FILE="$CONFIG_DIR/redis-url"

for file in "$DB_FILE" "$JWT_FILE"; do
  if [[ ! -f "$file" || -L "$file" ]]; then
    echo "Required secret file is missing or is not a regular file: $file" >&2
    echo "Run scripts/local/setup-api-secret-files.sh from a terminal first." >&2
    exit 1
  fi
done

if [[ ! -f "$REDIS_URL_FILE" || -L "$REDIS_URL_FILE" ]]; then
  echo "Private Redis URL file is missing or is not a regular file: $REDIS_URL_FILE" >&2
  echo "Run scripts/local/setup-redis-secret.sh from a terminal first." >&2
  exit 1
fi

# This launcher intentionally never sources .env and never accepts secrets
# from environment variables. Config.Load validates file permissions again.
unset PODLAB_DB_PASSWORD PODLAB_JWT_SECRET PODLAB_REDIS_URL
export PODLAB_DB_USER="podlab_runtime"
export PODLAB_DB_HOST="127.0.0.1"
export PODLAB_DB_PORT="5432"
export PODLAB_DB_NAME="podlab"
export PODLAB_DB_PASSWORD_FILE="$DB_FILE"
export PODLAB_JWT_SECRET_FILE="$JWT_FILE"
export PODLAB_REDIS_URL_FILE="$REDIS_URL_FILE"
export PODLAB_API_HOST="127.0.0.1"
export PODLAB_API_PORT="${PODLAB_API_PORT:-8081}"
export PODLAB_PAYMENT_PROVIDER="mock"
export PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION="${PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION:-false}"

cd "$ROOT_DIR/backend"
exec go run ./cmd/api
