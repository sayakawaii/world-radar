#!/usr/bin/env bash
# Installs or upgrades World Radar on this host. Runs as root, on the server.
#
# Idempotent. On first run it creates the service user, data directory and
# env file; later runs replace the binary and unit and leave the env alone
# except for secrets supplied with the deploy.
#
# The host also runs xray on 23456 and hysteria on UDP; nothing here touches
# them. When WORLDRADAR_PUBLIC_URL is https://<domain>, Caddy owns 80 and 443,
# obtains the certificate and proxies to World Radar on 127.0.0.1:8090.
# Otherwise World Radar listens on 80 itself.
set -euo pipefail

STAGE="${1:-/tmp/worldradar-stage}"
SERVICE_USER=worldradar
DATA_DIR=/var/lib/worldradar
CONF_DIR=/etc/worldradar
ENV_FILE="$CONF_DIR/env"
PUBLIC_URL="${PUBLIC_URL:-http://$(hostname -I | awk '{print $1}')}"

say() { printf '\033[36m==>\033[0m %s\n' "$*"; }

if [[ $EUID -ne 0 ]]; then
  echo "install.sh must run as root" >&2
  exit 1
fi

for guarded in 23456; do
  if ! ss -ltn | awk '{print $4}' | grep -qE "(^|[:.])$guarded$"; then
    echo "warning: expected a listener on $guarded before deploying; continuing" >&2
  fi
done

# --- hand port 80 over from AgentCloud ---------------------------------------
# AgentCloud is stopped and disabled, not removed: the disk has room and its
# data stays restorable.
if systemctl list-unit-files agentcloud.service >/dev/null 2>&1 && systemctl is-enabled --quiet agentcloud 2>/dev/null; then
  say "stopping and disabling agentcloud"
  systemctl disable --now agentcloud
elif systemctl is-active --quiet agentcloud 2>/dev/null; then
  systemctl stop agentcloud
fi

holder="$(ss -ltnp 2>/dev/null | awk '$4 ~ /[:.]80$/' | grep -oE '\("[^"]+"' | tr -d '("' | head -1 || true)"
if [[ -n "$holder" && "$holder" != worldradar && "$holder" != caddy ]]; then
  echo "port 80 is in use by $holder:" >&2
  ss -ltnp | grep -E '(^|[:.])80\b' >&2
  exit 1
fi

# --- service account and directories -----------------------------------------
if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
  say "creating the $SERVICE_USER system user"
  useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin "$SERVICE_USER"
fi
install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0750 "$DATA_DIR"
install -d -o root -g root -m 0750 "$CONF_DIR"

# --- env file -------------------------------------------------------------------
if [[ ! -f "$ENV_FILE" ]]; then
  say "creating $ENV_FILE"
  cat > "$ENV_FILE" <<EOF
# World Radar runtime configuration. Mode 0600, read by systemd as root.
WORLDRADAR_ADDR=:80
WORLDRADAR_DATA_DIR=$DATA_DIR
WORLDRADAR_PUBLIC_URL=$PUBLIC_URL
DEEPSEEK_API_KEY=
BARK_KEY=
EOF
fi
chmod 0600 "$ENV_FILE"
chown root:root "$ENV_FILE"

# Secrets arrive as a 0600 file in the stage, never on a command line.
set_env() {
  local key="$1" value="$2"
  if grep -qE "^$key=" "$ENV_FILE"; then
    sed -i "s|^$key=.*|$key=$value|" "$ENV_FILE"
  else
    echo "$key=$value" >> "$ENV_FILE"
  fi
}
if [[ -f "$STAGE/secrets" ]]; then
  while IFS='=' read -r key value; do
    [[ -z "$key" || -z "$value" ]] && continue
    case "$key" in
      DEEPSEEK_API_KEY|BARK_KEY|BARK_KEY_*|WORLDRADAR_PUBLIC_URL) say "setting $key"; set_env "$key" "$value" ;;
    esac
  done < "$STAGE/secrets"
  shred -u "$STAGE/secrets" 2>/dev/null || rm -f "$STAGE/secrets"
fi

env_get() { { grep -E "^$1=" "$ENV_FILE" || true; } | tail -1 | cut -d= -f2-; }

# --- https via caddy ---------------------------------------------------------------
domain=""
public_url="$(env_get WORLDRADAR_PUBLIC_URL)"
if [[ "$public_url" == https://* ]]; then
  domain="${public_url#https://}"
  domain="${domain%%/*}"
  if ! command -v caddy >/dev/null; then
    say "installing caddy"
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q caddy >/dev/null
  fi
  set_env WORLDRADAR_ADDR 127.0.0.1:8090
  # Other apps on this host (comm-coach) add their own sites/*.caddy, so the
  # root Caddyfile only imports and this script only owns radar.caddy.
  install -d -o root -g root -m 0755 /etc/caddy/sites
  if ! grep -qxF 'import /etc/caddy/sites/*.caddy' /etc/caddy/Caddyfile 2>/dev/null; then
    if [[ -s /etc/caddy/Caddyfile ]] && ! grep -q "Managed by World Radar" /etc/caddy/Caddyfile; then
      say "keeping the existing Caddyfile as sites/legacy.caddy"
      cp /etc/caddy/Caddyfile /etc/caddy/sites/legacy.caddy
    fi
    say "switching /etc/caddy/Caddyfile to import sites/*.caddy"
    cat > /etc/caddy/Caddyfile <<'EOF'
# Each app on this host writes its own file under /etc/caddy/sites/.
import /etc/caddy/sites/*.caddy
EOF
  fi
  say "writing /etc/caddy/sites/radar.caddy for $domain"
  cat > /etc/caddy/sites/radar.caddy <<EOF
# Managed by World Radar's install.sh.
$domain {
	@compressible not path /api/stream
	encode @compressible zstd gzip
	reverse_proxy 127.0.0.1:8090
}

# Requests by bare IP stay on plain HTTP.
http:// {
	reverse_proxy 127.0.0.1:8090
}
EOF
  if ! out="$(caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile 2>&1)"; then
    echo "$out" >&2
    exit 1
  fi
fi

# --- binary and unit ------------------------------------------------------------
say "installing the binary"
install -o root -g root -m 0755 "$STAGE/worldradar" /usr/local/bin/.worldradar.new
mv /usr/local/bin/.worldradar.new /usr/local/bin/worldradar

say "installing the systemd unit"
install -o root -g root -m 0644 "$STAGE/worldradar.service" /etc/systemd/system/worldradar.service
systemctl daemon-reload

if command -v ufw >/dev/null && ufw status | grep -q '^Status: active'; then
  for port in 80 ${domain:+443}; do
    if ! ufw status | grep -qE "^$port/tcp\s+ALLOW"; then
      say "opening $port/tcp"
      ufw allow "$port/tcp"
    fi
  done
fi

# --- start ----------------------------------------------------------------------
say "restarting the service"
systemctl enable --quiet worldradar
systemctl restart worldradar
if [[ -n "$domain" ]]; then
  systemctl enable --quiet caddy
  # Reload keeps the other sites' connections and certificates in place.
  systemctl reload caddy 2>/dev/null || systemctl restart caddy
fi

addr="$(env_get WORLDRADAR_ADDR)"
[[ "$addr" == :* ]] && addr="127.0.0.1$addr"
for i in $(seq 1 30); do
  if curl -fsS --max-time 2 "http://$addr/healthz" >/dev/null 2>&1; then
    say "healthy after ${i}s"
    break
  fi
  if ! systemctl is-active --quiet worldradar; then
    echo "the service failed to start:" >&2
    journalctl -u worldradar -n 40 --no-pager >&2
    exit 1
  fi
  sleep 1
  if [[ $i -eq 30 ]]; then
    echo "the service is running but never became healthy:" >&2
    journalctl -u worldradar -n 40 --no-pager >&2
    exit 1
  fi
done

echo
say "state after deploy"
systemctl --no-pager --lines=0 status worldradar | head -3
echo "  agentcloud: $(systemctl is-active agentcloud 2>/dev/null || true) / $(systemctl is-enabled agentcloud 2>/dev/null || true)"
[[ -n "$domain" ]] && echo "  caddy:      $(systemctl is-active caddy) (https://$domain)"
systemctl is-active xray >/dev/null 2>&1 && echo "  xray:       $(systemctl is-active xray)"
systemctl is-active hysteria-server >/dev/null 2>&1 && echo "  hysteria:   $(systemctl is-active hysteria-server)"
echo "  listeners:"
ss -ltnp | awk 'NR>1 {printf "    %s  %s\n", $4, $6}' | sed 's/users:(//; s/)$//'
echo "  memory: $(systemctl show worldradar -p MemoryCurrent --value | awk '{printf "%.1f MB", $1/1048576}') of $(systemctl show worldradar -p MemoryMax --value | awk '{printf "%.0f MB", $1/1048576}')"
