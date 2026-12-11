#!/usr/bin/env bash
set -Eeuo pipefail

CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/podlab"
DB_FILE="$CONFIG_DIR/runtime-db-password"
JWT_FILE="$CONFIG_DIR/jwt-secret"

if [[ -L "$CONFIG_DIR" ]]; then
  echo "Refusing a symbolic-link secret directory." >&2
  exit 1
fi
mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"

if [[ -e "$DB_FILE" || -L "$DB_FILE" || -e "$JWT_FILE" || -L "$JWT_FILE" ]]; then
  echo "Secret files already exist. No file was changed." >&2
  echo "Review them locally before deciding whether to replace them." >&2
  exit 1
fi

read -r -s -p "Runtime DB password (same value set with psql \\password podlab_runtime): " db_password
printf '\n'
read -r -s -p "Confirm runtime DB password: " db_password_confirm
printf '\n'
if [[ -z "$db_password" || "$db_password" != "$db_password_confirm" ]]; then
  echo "DB passwords are empty or do not match. Nothing was saved." >&2
  exit 1
fi

read -r -s -p "Current PodLab JWT signing secret (at least 32 bytes): " jwt_secret
printf '\n'
read -r -s -p "Confirm JWT signing secret: " jwt_secret_confirm
printf '\n'
if [[ ${#jwt_secret} -lt 32 || "$jwt_secret" != "$jwt_secret_confirm" ]]; then
  echo "JWT secrets are too short or do not match. Nothing was saved." >&2
  exit 1
fi

umask 077
db_tmp=""
jwt_tmp=""
db_installed=0
jwt_installed=0
success=0
cleanup() {
  [[ -z "$db_tmp" ]] || rm -f "$db_tmp"
  [[ -z "$jwt_tmp" ]] || rm -f "$jwt_tmp"
  if [[ "$success" != "1" ]]; then
    [[ "$db_installed" != "1" ]] || rm -f "$DB_FILE"
    [[ "$jwt_installed" != "1" ]] || rm -f "$JWT_FILE"
  fi
}
trap cleanup EXIT

db_tmp="$(mktemp "$CONFIG_DIR/.runtime-db-password.XXXXXX")"
jwt_tmp="$(mktemp "$CONFIG_DIR/.jwt-secret.XXXXXX")"
printf '%s' "$db_password" > "$db_tmp"
printf '%s' "$jwt_secret" > "$jwt_tmp"
chmod 600 "$db_tmp" "$jwt_tmp"

mv "$db_tmp" "$DB_FILE"
db_tmp=""
db_installed=1
mv "$jwt_tmp" "$JWT_FILE"
jwt_tmp=""
jwt_installed=1
success=1
trap - EXIT
unset db_password db_password_confirm jwt_secret jwt_secret_confirm

echo "PodLab runtime secret files saved with directory mode 700 and file mode 600."
echo "Secret values were not displayed. No project .env file was read or changed."
