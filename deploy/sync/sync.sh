#!/bin/bash
# vpsdash-sync
#
#   Change on the VPS  -> committed and pushed to GitHub once writing has been
#                         quiet for $QUIET seconds.
#   Change on GitHub   -> fetched every $POLL seconds and rebased in.
#   Either way, if the dashboard's own code changed, it is rebuilt and
#   restarted. The build runs the tests; if they fail the old version keeps
#   running.
#
# Never pushes what looks like a secret (.env, private keys, tokens): those
# changes are held back and reported in the log.
set -uo pipefail

REPO=${REPO:?}
BRANCH=${BRANCH:-main}
REMOTE=${REMOTE:?}
QUIET=${QUIET:-8}
POLL=${POLL:-30}
KEY=${KEY:-/keys/id_ed25519}
# Empty: work it out from the compose profiles in .env (minus sync itself).
DEPLOY_SERVICES=${DEPLOY_SERVICES:-}
# Paths that make up the running dashboard.
DEPLOY_PATHS=(Dockerfile go.mod go.sum main.go internal docker-compose.yml deploy/tailscale deploy/router)

export HOME=/tmp/home
export GIT_SSH_COMMAND="ssh -i $KEY -o IdentitiesOnly=yes -o UserKnownHostsFile=/keys/known_hosts -o StrictHostKeyChecking=yes -o BatchMode=yes"
mkdir -p "$HOME"
cd "$REPO" || exit 1
if [ -z "$DEPLOY_SERVICES" ]; then
  DEPLOY_SERVICES=$(docker compose --project-directory "$REPO" -p vpsdash config --services 2>/dev/null | grep -vx sync | tr '\n' ' ')
  [ -n "$DEPLOY_SERVICES" ] || DEPLOY_SERVICES="agent panel"
fi

last_msg=""
log() { [ "$*" = "$last_msg" ] && return; last_msg="$*"; printf '%s %s\n' "$(date '+%F %T')" "$*"; }

SECRET_NAME='(^|/)(\.env(\.[^/]*)?|[^/]*\.(pem|key|p12|pfx)|id_(rsa|ecdsa|ed25519)[^/]*|credentials\.json)$'
SECRET_TEXT='(gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|xox[abprs]-[A-Za-z0-9-]{20,}|tskey-[a-z]+-[A-Za-z0-9]{10,})'

commit_local() {
  git add -A || return 1
  git diff --cached --quiet && return 0
  local files bad
  mapfile -t files < <(git diff --cached --name-only --diff-filter=ACMR)
  bad=$(printf '%s\n' "${files[@]}" | grep -E "$SECRET_NAME")
  [ -z "$bad" ] && [ ${#files[@]} -gt 0 ] && bad=$(git grep --cached -lE "$SECRET_TEXT" -- "${files[@]}" 2>/dev/null)
  if [ -n "$bad" ]; then
    mapfile -t badfiles <<<"$bad"
    git reset -q -- "${badfiles[@]}"
    log "DITAHAN, tidak di-push: kemungkinan berisi rahasia -> $(echo $bad). Hapus file itu atau masukkan ke .gitignore."
    git diff --cached --quiet && return 0
  fi
  local names n
  names=$(git diff --cached --name-only | head -3 | tr '\n' ' ')
  n=$(git diff --cached --name-only | wc -l)
  [ "$n" -gt 3 ] && names="$names+$((n - 3)) lainnya"
  git commit -q -m "sync: $names" && log "commit: $names"
}

pulled=0
sync_remote() {
  pulled=0
  git fetch -q "$REMOTE" "$BRANCH" 2>/tmp/fetch.err || { log "fetch gagal: $(tail -1 /tmp/fetch.err)"; return 1; }
  if ! git merge-base --is-ancestor FETCH_HEAD HEAD; then
    if git rebase -q --autostash FETCH_HEAD >/dev/null 2>&1; then
      pulled=1
      log "ambil dari GitHub: $(git log -1 --format=%s FETCH_HEAD)"
    else
      git rebase --abort >/dev/null 2>&1
      log "KONFLIK dengan GitHub, sinkron berhenti sampai diselesaikan manual (git pull --rebase)."
      return 1
    fi
  fi
  if [ "$(git rev-parse HEAD)" != "$(git rev-parse FETCH_HEAD)" ]; then
    git push -q "$REMOTE" "HEAD:$BRANCH" 2>/tmp/push.err || { log "push gagal: $(tail -1 /tmp/push.err)"; return 1; }
    log "push: $(git log -1 --format='%h %s')"
  fi
  # Keep the host's view of origin current, so `git status` agrees.
  git update-ref "refs/remotes/origin/$BRANCH" HEAD
}

deployed=$(git rev-parse HEAD)
failed=""
deploy() {
  local head
  head=$(git rev-parse HEAD)
  [ "$head" = "$deployed" ] || [ "$head" = "$failed" ] && return 0
  git diff --quiet "$deployed" "$head" -- "${DEPLOY_PATHS[@]}" && { deployed=$head; return 0; }
  log "membangun ulang dashboard untuk $(git log -1 --format=%h)..."
  if docker compose --project-directory "$REPO" -p vpsdash up -d --build $DEPLOY_SERVICES >/tmp/deploy.log 2>&1; then
    deployed=$head; failed=""
    log "dashboard diperbarui ke $(git log -1 --format='%h %s')"
  else
    failed=$head
    log "BUILD GAGAL, versi lama tetap jalan: $(grep -iE 'error|fail' /tmp/deploy.log | tail -2 | tr '\n' ' ')"
  fi
  git diff --quiet "$deployed" "$head" -- deploy/sync 2>/dev/null ||
    log "kode sync berubah: jalankan 'docker compose up -d --build sync' untuk memakainya"
}

watch() { inotifywait -qq -r -t "$1" -e close_write,create,delete,move --exclude '/\.git(/|$)' "$REPO"; }

log "mulai: $REPO <-> $REMOTE ($BRANCH), cek GitHub tiap ${POLL}s"
while true; do
  commit_local
  sync_remote
  deploy
  # Wait for a local change or the next poll; after a change, wait until
  # writing has stopped so a half-saved file is not committed.
  if watch "$POLL"; then
    while watch "$QUIET"; do :; done
  fi
done
