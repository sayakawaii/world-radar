#!/usr/bin/env bash
# Ships World Radar to a host. Runs locally.
#
#   ./deploy/deploy.sh root@64.176.54.200
#
# Expects "make release". Secrets are taken from the local environment or
# .env (DEEPSEEK_API_KEY, BARK_KEY, BARK_KEY_*, WORLDRADAR_PUBLIC_URL) and shipped as a
# 0600 file. Behind an HTTP proxy, set SSH_PROXY to an ssh ProxyCommand, e.g.
#   SSH_PROXY='corkscrew <proxy-host> <proxy-port> %h %p'
set -euo pipefail

TARGET="${1:-${DEPLOY_USER:-root}@${DEPLOY_HOST:-64.176.54.200}}"
STAGE=/tmp/worldradar-stage
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SSH_OPTS=(-o ConnectTimeout=15)
[[ -n "${SSH_PROXY:-}" ]] && SSH_OPTS+=(-o "ProxyCommand=$SSH_PROXY")

say() { printf '\033[36m==>\033[0m %s\n' "$*"; }

server="$ROOT/bin/worldradar-linux-amd64"
if [[ ! -f "$server" ]]; then
  echo "missing $server; run 'make release' first" >&2
  exit 1
fi
if ! grep -qa 'assets/index-' "$server"; then
  echo "warning: the frontend does not appear to be embedded; run 'make release'" >&2
fi

if [[ -f "$ROOT/.env" ]]; then
  set -a
  # shellcheck disable=SC1091
  . "$ROOT/.env"
  set +a
fi
host="${TARGET#*@}"

secrets="$(mktemp)"
chmod 0600 "$secrets"
trap 'rm -f "$secrets"' EXIT
{
  [[ -n "${DEEPSEEK_API_KEY:-}" ]] && echo "DEEPSEEK_API_KEY=$DEEPSEEK_API_KEY"
  [[ -n "${BARK_KEY:-}" ]] && echo "BARK_KEY=$BARK_KEY"
  # Per-user keys, named by bark_env in config.yaml.
  while IFS='=' read -r key value; do
    [[ -n "$value" ]] && echo "$key=$value"
  done < <(env | grep -E '^BARK_KEY_[A-Z0-9_]+=' || true)
  echo "WORLDRADAR_PUBLIC_URL=${DEPLOY_PUBLIC_URL:-${WORLDRADAR_PUBLIC_URL:-http://$host}}"
} > "$secrets"

say "target $TARGET"
say "binary $(du -h "$server" | cut -f1)"
ssh "${SSH_OPTS[@]}" "$TARGET" "rm -rf $STAGE && mkdir -m 0700 -p $STAGE"
scp -q "${SSH_OPTS[@]}" "$server" "$TARGET:$STAGE/worldradar"
scp -q "${SSH_OPTS[@]}" "$ROOT/deploy/worldradar.service" "$ROOT/deploy/install.sh" "$TARGET:$STAGE/"
scp -q "${SSH_OPTS[@]}" "$secrets" "$TARGET:$STAGE/secrets"

say "running the installer"
ssh "${SSH_OPTS[@]}" "$TARGET" "chmod +x $STAGE/install.sh && $STAGE/install.sh $STAGE"
ssh "${SSH_OPTS[@]}" "$TARGET" "rm -rf $STAGE"
say "deployed: ${DEPLOY_PUBLIC_URL:-${WORLDRADAR_PUBLIC_URL:-http://$host}}/"
