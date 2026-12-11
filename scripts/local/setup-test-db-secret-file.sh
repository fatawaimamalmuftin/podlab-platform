#!/usr/bin/env bash
set -Eeuo pipefail

CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/podlab"
PASSWORD_FILE="$CONFIG_DIR/test-db-password"

if [[ -L "$CONFIG_DIR" ]]; then
  echo "Refusing a symbolic-link secret directory." >&2
  exit 1
fi
mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"

if [[ -e "$PASSWORD_FILE" || -L "$PASSWORD_FILE" ]]; then
  echo "Test database secret file already exists. No file was changed." >&2
  exit 1
fi

read -r -s -p "Dedicated podlab_test database password: " password
printf '\n'
read -r -s -p "Confirm test database password: " password_confirm
printf '\n'
if [[ -z "$password" || "$password" != "$password_confirm" ]]; then
  echo "Passwords are empty or do not match. Nothing was saved." >&2
  exit 1
fi

umask 077
tmp_file=""
success=0
cleanup() {
  [[ -z "$tmp_file" ]] || rm -f "$tmp_file"
  if [[ "$success" != "1" ]]; then
    rm -f "$PASSWORD_FILE"
  fi
}
trap cleanup EXIT

tmp_file="$(mktemp "$CONFIG_DIR/.test-db-password.XXXXXX")"
printf '%s' "$password" > "$tmp_file"
chmod 600 "$tmp_file"
mv "$tmp_file" "$PASSWORD_FILE"
tmp_file=""
success=1
trap - EXIT
unset password password_confirm

echo "Test database secret saved with directory mode 700 and file mode 600."
echo "The password was not displayed."
