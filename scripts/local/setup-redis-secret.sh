#!/usr/bin/env bash
set -Eeuo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
PROJECT_ENV="$ROOT_DIR/.env"
CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/podlab"
REDIS_URL_FILE="$CONFIG_DIR/redis-url"

if [[ -L "$PROJECT_ENV" || ! -f "$PROJECT_ENV" ]]; then
  echo "Project .env must exist as a regular file and must not be a symlink." >&2
  exit 1
fi
if [[ -L "$CONFIG_DIR" ]]; then
  echo "Refusing a symbolic-link secret directory." >&2
  exit 1
fi
mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"

if [[ -e "$REDIS_URL_FILE" || -L "$REDIS_URL_FILE" ]]; then
  echo "Redis URL file already exists. No file was changed." >&2
  echo "Review it locally before deciding whether to replace it." >&2
  exit 1
fi

password="$(sed -n 's/^PODLAB_REDIS_PASSWORD=//p' "$PROJECT_ENV" | head -n 1)"
if [[ -z "$password" ]]; then
  password="$(openssl rand -hex 32)"
  printf '\nPODLAB_REDIS_PASSWORD=%s\n' "$password" >> "$PROJECT_ENV"
fi

if [[ ! "$password" =~ ^[A-Fa-f0-9]{64,}$ ]]; then
  echo "PODLAB_REDIS_PASSWORD must be a hexadecimal secret of at least 64 characters." >&2
  exit 1
fi

chmod 600 "$PROJECT_ENV"
umask 077
tmp_file="$(mktemp "$CONFIG_DIR/.redis-url.XXXXXX")"
success=0
cleanup() {
  [[ -z "${tmp_file:-}" ]] || rm -f "$tmp_file"
  if [[ "$success" != "1" ]]; then
    rm -f "$REDIS_URL_FILE"
  fi
}
trap cleanup EXIT

printf 'redis://default:%s@127.0.0.1:8000/0' "$password" > "$tmp_file"
chmod 600 "$tmp_file"
mv "$tmp_file" "$REDIS_URL_FILE"
tmp_file=""
success=1
trap - EXIT
unset password

echo "Redis authentication configured."
echo "Project .env permissions: 600."
echo "Private Redis URL saved with directory mode 700 and file mode 600."
echo "No secret values were displayed."
