#!/bin/sh
# Claude Code hook bridge: forwards Stop / Notification hook payloads from
# stdin to the vpsdash hostwatch unix socket. Always exits 0 so it never
# disrupts Claude Code.
SOCK="${VD_HOSTWATCH_SOCKET:-$HOME/.local/state/vpsdash-term/notify.sock}"
[ -S "$SOCK" ] || exit 0
curl -sS --max-time 4 --unix-socket "$SOCK" \
  -H 'Content-Type: application/json' --data-binary @- \
  http://localhost/hook/claude >/dev/null 2>&1 || true
exit 0
