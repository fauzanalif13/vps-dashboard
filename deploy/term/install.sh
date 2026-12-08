#!/bin/sh
# Install or update the terminal service (systemd user service, no root).
#   ~/vps-dashboard/deploy/term/install.sh
# Updating restarts the service, which ends open terminal sessions.
set -eu
cd "$(dirname "$0")/../.."
BIN="$HOME/.local/lib/vpsdash"
SOCKDIR="$HOME/.local/state/vpsdash-term"
UNIT="$HOME/.config/systemd/user"

docker image inspect vpsdash:local >/dev/null 2>&1 || docker compose build agent
mkdir -p "$BIN" "$SOCKDIR" "$UNIT"
chmod 711 "$SOCKDIR"
id=$(docker create vpsdash:local)
trap 'docker rm -f "$id" >/dev/null 2>&1 || true' EXIT
docker cp "$id:/vpsdash" "$BIN/vpsdash.new" >/dev/null
chmod 755 "$BIN/vpsdash.new"
new=$(sha256sum "$BIN/vpsdash.new" | cut -d' ' -f1)
old=$(sha256sum "$BIN/vpsdash" 2>/dev/null | cut -d' ' -f1 || true)
mv -f "$BIN/vpsdash.new" "$BIN/vpsdash"
cp deploy/term/vpsdash-term.service "$UNIT/vpsdash-term.service"

# Keep user services running without an SSH login and after a reboot.
loginctl show-user "$(id -un)" -p Linger 2>/dev/null | grep -q yes || loginctl enable-linger 2>/dev/null ||
  echo "PERINGATAN: jalankan 'sudo loginctl enable-linger $(id -un)' agar terminal tetap jalan setelah reboot." >&2

systemctl --user daemon-reload
systemctl --user enable vpsdash-term.service >/dev/null 2>&1
if [ "$new" != "$old" ] || ! systemctl --user is-active -q vpsdash-term.service; then
  systemctl --user restart vpsdash-term.service
fi
sleep 1
systemctl --user is-active vpsdash-term.service >/dev/null && echo "vpsdash-term aktif: $SOCKDIR/term.sock"
