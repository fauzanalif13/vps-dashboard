#!/bin/sh
# Install or update the host-side notification helpers (no root):
#   - vpsdash-hostwatch systemd user service (terminal & Claude Code progress)
#   - Claude Code Stop/Notification hook bridge in ~/.claude/settings.json
# Does NOT restart vpsdash-term, so open terminal/Claude Code sessions stay alive.
set -eu
cd "$(dirname "$0")/../.."
BIN="$HOME/.local/lib/vpsdash"
SOCKDIR="$HOME/.local/state/vpsdash-term"
STATE="$HOME/.local/state/vpsdash-notify"
UNIT="$HOME/.config/systemd/user"
mkdir -p "$BIN" "$SOCKDIR" "$STATE" "$UNIT"
chmod 711 "$SOCKDIR"

# Refresh the binary from the built dashboard image (running processes keep
# their old inode, so term/panel/agent are not interrupted).
if docker image inspect vpsdash:local >/dev/null 2>&1; then
  id=$(docker create vpsdash:local)
  docker cp "$id:/vpsdash" "$BIN/vpsdash.new" >/dev/null
  docker rm -f "$id" >/dev/null 2>&1 || true
  chmod 755 "$BIN/vpsdash.new"
  mv -f "$BIN/vpsdash.new" "$BIN/vpsdash"
else
  echo "PERINGATAN: image vpsdash:local belum ada; bangun dulu dengan docker compose build." >&2
fi

cp deploy/notify/vpsdash-hostwatch.service "$UNIT/vpsdash-hostwatch.service"
cp deploy/notify/claude-hook.sh "$BIN/claude-hook.sh"
cp deploy/notify/claude-journal.py "$BIN/claude-journal.py"
chmod 755 "$BIN/claude-hook.sh" "$BIN/claude-journal.py"

# Add Stop and Notification hooks to ~/.claude/settings.json once.
python3 - "$HOME/.claude/settings.json" "$BIN/claude-hook.sh" "$BIN/claude-journal.py" <<'PY'
import json, os, shutil, sys
path, hook, journal = sys.argv[1], sys.argv[2], sys.argv[3]
os.makedirs(os.path.dirname(path), exist_ok=True)
data = {}
if os.path.exists(path):
    with open(path) as f:
        data = json.load(f)
hooks = data.setdefault('hooks', {})
changed = False
for event in ('Stop', 'Notification'):
    arr = hooks.setdefault(event, [])
    if not isinstance(arr, list):
        arr = hooks[event] = []
    exists = any('claude-hook.sh' in json.dumps(item) for item in arr)
    if not exists:
        arr.append({'hooks': [{'type': 'command', 'command': hook}]})
        changed = True
# Stop hook kedua: catat pesan/perintah/keputusan ke Drive 0. AI ASSISTANT/8. LOGS.
arr = hooks.setdefault('Stop', [])
if not isinstance(arr, list):
    arr = hooks['Stop'] = []
if not any('claude-journal.py' in json.dumps(item) for item in arr):
    arr.append({'hooks': [{'type': 'command', 'command': 'python3 ' + journal}]})
    changed = True
if changed:
    tmp = path + '.tmp'
    with open(tmp, 'w') as f:
        json.dump(data, f, indent=2, ensure_ascii=False)
        f.write('\n')
    if os.path.exists(path):
        shutil.copymode(path, tmp)
    os.replace(tmp, path)
    print('hook Claude Code dipasang di', path)
PY

loginctl show-user "$(id -un)" -p Linger 2>/dev/null | grep -q yes || loginctl enable-linger 2>/dev/null ||
  echo "PERINGATAN: jalankan 'sudo loginctl enable-linger $(id -un)' agar hostwatch tetap jalan setelah reboot." >&2

systemctl --user daemon-reload
systemctl --user enable vpsdash-hostwatch.service >/dev/null 2>&1 || true
systemctl --user restart vpsdash-hostwatch.service
sleep 1
systemctl --user is-active vpsdash-hostwatch.service >/dev/null && echo "vpsdash-hostwatch aktif: $SOCKDIR/notify.sock"
