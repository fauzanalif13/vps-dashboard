#!/bin/sh
# Entrypoint for vpsdash_tailscale (replaces the image's containerboot).
#
# containerboot gives up on an interactive login after 60 seconds and the
# container restarts with a NEW login link, so a link opened a little late
# never works. Here `tailscale up --timeout=0` waits as long as needed: the
# link in `docker logs vpsdash_tailscale` stays valid until it is used.
set -u
S=/tmp/tailscaled.sock
ts() { tailscale --socket="$S" "$@"; }

tailscaled --socket="$S" --statedir=/var/lib/tailscale --tun=userspace-networking &
pid=$!
trap 'kill -TERM "$pid" 2>/dev/null; wait "$pid"; exit 0' TERM INT

i=0
while [ ! -S "$S" ]; do
  sleep 0.5; i=$((i + 1))
  [ "$i" -gt 120 ] && { echo "tailscaled tidak mulai" >&2; exit 1; }
done

(
  if [ -n "${TS_AUTHKEY:-}" ]; then
    ts up --hostname="${TS_HOSTNAME:-vpsdash}" --auth-key="$TS_AUTHKEY" --timeout=0
  else
    ts status >/dev/null 2>&1 || echo "Login Tailscale: buka link di bawah (berlaku sampai dipakai)."
    ts up --hostname="${TS_HOSTNAME:-vpsdash}" --timeout=0
  fi || exit 1
  # HTTPS needs "HTTPS Certificates" on in the Tailscale admin (DNS page);
  # without it, fall back to plain HTTP (still encrypted by WireGuard).
  if ts serve --bg --yes --https=443 "${TS_TARGET:-http://panel:8080}" >/dev/null 2>&1; then
    echo "Dashboard siap: https://$(ts status --json | sed -n 's/^ *"DNSName": *"\([^"]*\)\.",*$/\1/p' | head -1)"
  else
    ts serve --bg --yes --http=80 "${TS_TARGET:-http://panel:8080}" >/dev/null &&
      echo "HTTPS belum aktif di tailnet; dashboard di http://$(ts status --json | sed -n 's/^ *"DNSName": *"\([^"]*\)\.",*$/\1/p' | head -1)"
  fi
) &

wait "$pid"
