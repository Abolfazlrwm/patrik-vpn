#!/usr/bin/env bash
# PATRIK VPN — one-command WireGuard server for the desktop "own server" mode.
#
#   curl -fsSLO https://raw.githubusercontent.com/<you>/<repo>/main/infrastructure/vpn-nodes/patrik-wg.sh
#   sudo bash patrik-wg.sh install            # set up the server (Ubuntu 22.04/24.04, Debian 12)
#   sudo bash patrik-wg.sh add laptop         # new client: prints a QR code, writes laptop.conf
#   sudo bash patrik-wg.sh list | remove NAME | show NAME
#
# Import the printed/written .conf in PATRIK VPN → "Use my own WireGuard server".
#
# Settings (environment, optional): WG_PORT (51820), WG_SUBNET (10.66.66), WG_DNS (1.1.1.1, 1.0.0.1),
# WG_ENDPOINT (public IP or DNS name; detected otherwise), WG_IFACE (wg0), NO_SYSTEMD=1 (containers).
set -euo pipefail
umask 077

WG_IFACE="${WG_IFACE:-wg0}"
WG_PORT="${WG_PORT:-51820}"
WG_SUBNET="${WG_SUBNET:-10.66.66}"
WG_DNS="${WG_DNS:-1.1.1.1, 1.0.0.1}"
WG_DIR="/etc/wireguard"
SERVER_CONF="$WG_DIR/$WG_IFACE.conf"
CLIENT_DIR="$WG_DIR/clients"
STATE="$WG_DIR/patrik-wg.env"

die() { echo "error: $*" >&2; exit 1; }
need_root() { [ "$(id -u)" -eq 0 ] || die "run as root (sudo bash $0 $*)"; }

valid_name() { [[ "$1" =~ ^[A-Za-z0-9_-]{1,32}$ ]] || die "client name must be 1-32 letters, digits, - or _"; }

default_iface() { ip -4 route show default | awk '{for (i=1;i<=NF;i++) if ($i=="dev") {print $(i+1); exit}}'; }

detect_endpoint() {
  if [ -n "${WG_ENDPOINT:-}" ]; then echo "$WG_ENDPOINT"; return; fi
  local ip=""
  for url in https://api.ipify.org https://ifconfig.me/ip https://icanhazip.com; do
    ip="$(curl -4 -fsS --max-time 5 "$url" 2>/dev/null | tr -d '[:space:]')" || true
    [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] && { echo "$ip"; return; }
  done
  # Fall back to the address of the default route (correct on most VPS).
  ip -4 route get 1.1.1.1 | awk '{for (i=1;i<=NF;i++) if ($i=="src") {print $(i+1); exit}}'
}

service() { # start|stop|reload
  if [ "${NO_SYSTEMD:-0}" = "1" ]; then
    case "$1" in
      start) wg-quick up "$WG_IFACE" ;;
      stop) wg-quick down "$WG_IFACE" || true ;;
      reload) wg syncconf "$WG_IFACE" <(wg-quick strip "$WG_IFACE") ;;
    esac
  else
    case "$1" in
      start) systemctl enable --now "wg-quick@$WG_IFACE" ;;
      stop) systemctl disable --now "wg-quick@$WG_IFACE" || true ;;
      reload) wg syncconf "$WG_IFACE" <(wg-quick strip "$WG_IFACE") ;;
    esac
  fi
}

cmd_install() {
  need_root install
  [ -f "$SERVER_CONF" ] && die "$SERVER_CONF already exists (use add/list, or remove it first)"
  [[ "$WG_PORT" =~ ^[0-9]+$ ]] && [ "$WG_PORT" -ge 1 ] && [ "$WG_PORT" -le 65535 ] || die "WG_PORT invalid"
  [[ "$WG_SUBNET" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "WG_SUBNET must look like 10.66.66"
  if command -v apt-get >/dev/null; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    apt-get install -y -qq --no-install-recommends wireguard-tools iptables iproute2 qrencode curl ca-certificates >/dev/null
  fi
  command -v wg >/dev/null || die "wireguard-tools missing (install it with your package manager)"
  local wan endpoint key
  wan="$(default_iface)"; [ -n "$wan" ] || die "no default route"
  endpoint="$(detect_endpoint)"; [ -n "$endpoint" ] || die "cannot detect the public address; set WG_ENDPOINT"
  mkdir -p "$CLIENT_DIR"
  key="$(wg genkey)"
  cat >"$SERVER_CONF" <<EOF
# Managed by patrik-wg.sh
[Interface]
Address = $WG_SUBNET.1/24
ListenPort = $WG_PORT
PrivateKey = $key
PostUp = iptables -t nat -A POSTROUTING -s $WG_SUBNET.0/24 -o $wan -j MASQUERADE; iptables -A FORWARD -i %i -j ACCEPT; iptables -A FORWARD -o %i -m state --state RELATED,ESTABLISHED -j ACCEPT
PostDown = iptables -t nat -D POSTROUTING -s $WG_SUBNET.0/24 -o $wan -j MASQUERADE; iptables -D FORWARD -i %i -j ACCEPT; iptables -D FORWARD -o %i -m state --state RELATED,ESTABLISHED -j ACCEPT
EOF
  printf 'ENDPOINT=%q\nPORT=%q\nSUBNET=%q\nDNS=%q\n' "$endpoint" "$WG_PORT" "$WG_SUBNET" "$WG_DNS" >"$STATE"
  # Forwarding for the tunnel (persisted; skipped where /proc/sys is read-only).
  echo "net.ipv4.ip_forward = 1" >/etc/sysctl.d/99-patrik-wg.conf
  sysctl -q -w net.ipv4.ip_forward=1 2>/dev/null || echo "note: could not set net.ipv4.ip_forward (container?)"
  if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q "Status: active"; then
    ufw allow "$WG_PORT/udp" >/dev/null
  fi
  service start
  echo "WireGuard server ready on $endpoint:$WG_PORT/udp ($WG_IFACE)."
  echo "Open UDP port $WG_PORT in your provider's firewall, then: sudo bash $0 add <name>"
}

load_state() {
  [ -f "$SERVER_CONF" ] && [ -f "$STATE" ] || die "server not installed (sudo bash $0 install)"
  # shellcheck disable=SC1090
  . "$STATE"
}

next_ip() {
  local used n
  used="$(grep -hoE "AllowedIPs = $SUBNET\.[0-9]+/32" "$SERVER_CONF" | grep -oE "\.[0-9]+/" | tr -d './' || true)"
  for n in $(seq 2 254); do
    grep -qx "$n" <<<"$used" || { echo "$SUBNET.$n"; return; }
  done
  die "no free addresses in $SUBNET.0/24"
}

cmd_add() {
  need_root add
  local name="${1:-}"; valid_name "$name"; load_state
  [ -f "$CLIENT_DIR/$name.conf" ] && die "client $name exists"
  local priv pub psk ip server_pub
  priv="$(wg genkey)"; pub="$(wg pubkey <<<"$priv")"; psk="$(wg genpsk)"; ip="$(next_ip)"
  server_pub="$(grep -m1 '^PrivateKey' "$SERVER_CONF" | sed 's/^PrivateKey *= *//' | wg pubkey)"
  cat >>"$SERVER_CONF" <<EOF

# client: $name
[Peer]
PublicKey = $pub
PresharedKey = $psk
AllowedIPs = $ip/32
EOF
  local host="$ENDPOINT"; [[ "$host" == *:* ]] && host="[$host]"
  cat >"$CLIENT_DIR/$name.conf" <<EOF
[Interface]
PrivateKey = $priv
Address = $ip/32
DNS = $DNS

[Peer]
PublicKey = $server_pub
PresharedKey = $psk
Endpoint = $host:$PORT
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
EOF
  service reload
  echo "Client $name: $CLIENT_DIR/$name.conf"
  command -v qrencode >/dev/null && qrencode -t ansiutf8 <"$CLIENT_DIR/$name.conf" || true
}

cmd_remove() {
  need_root remove
  local name="${1:-}"; valid_name "$name"; load_state
  [ -f "$CLIENT_DIR/$name.conf" ] || die "no client $name"
  # Drop the "# client: NAME" block (comment + [Peer] + 3 lines + blank line before it).
  awk -v tag="# client: $name" '
    $0 == tag { skip = 5; if (prev_blank) { lines-- } next }
    skip > 0 { skip--; next }
    { buf[++lines] = $0; prev_blank = ($0 == "") }
    END { for (i = 1; i <= lines; i++) print buf[i] }' "$SERVER_CONF" >"$SERVER_CONF.tmp"
  mv "$SERVER_CONF.tmp" "$SERVER_CONF"
  rm -f "$CLIENT_DIR/$name.conf"
  service reload
  echo "Client $name removed (its key can no longer connect)."
}

cmd_list() {
  load_state
  echo "Server: $ENDPOINT:$PORT  subnet $SUBNET.0/24"
  for f in "$CLIENT_DIR"/*.conf; do [ -e "$f" ] && basename "$f" .conf; done
  echo "Peers (public key, last handshake as Unix time; 0 = never):"
  wg show "$WG_IFACE" latest-handshakes 2>/dev/null || true
}

cmd_show() {
  need_root show
  local name="${1:-}"; valid_name "$name"
  [ -f "$CLIENT_DIR/$name.conf" ] || die "no client $name"
  cat "$CLIENT_DIR/$name.conf"
  command -v qrencode >/dev/null && qrencode -t ansiutf8 <"$CLIENT_DIR/$name.conf" || true
}

case "${1:-}" in
  install) cmd_install ;;
  add) cmd_add "${2:-}" ;;
  remove) cmd_remove "${2:-}" ;;
  list) cmd_list ;;
  show) cmd_show "${2:-}" ;;
  *) sed -n '2,13p' "$0"; exit 2 ;;
esac
