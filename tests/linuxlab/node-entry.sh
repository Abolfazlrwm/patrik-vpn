#!/bin/sh
# VPN node container entry point. Mirrors the Ansible "wireguard" role:
# kernel WireGuard interface wg0 holding the tunnel gateway addresses, NAT to
# the outer interface, forwarding only from the tunnel, then the node agent in
# kernel mode (it configures keys and peers over netlink). Falls back to the
# userspace backend only when the kernel has no WireGuard support.
set -eu
if ip link add wg0 type wireguard 2>/dev/null; then
  ip address add "${GW4}/${BITS4}" dev wg0
  if [ -n "${GW6:-}" ]; then ip -6 address add "${GW6}/${BITS6}" dev wg0; fi
  ip link set wg0 up
  export PATRIK_NODE_MODE=kernel
else
  echo "kernel WireGuard unavailable; using the userspace backend" >&2
  export PATRIK_NODE_MODE=userspace
fi
nft -f - <<EOF
table inet patriklab {
  chain forward {
    type filter hook forward priority 0; policy drop;
    iifname "wg0" oifname "eth0" accept
    iifname "eth0" oifname "wg0" ct state established,related accept
  }
}
table ip patriklab_nat {
  chain postrouting {
    type nat hook postrouting priority 100;
    oifname "eth0" masquerade
  }
}
EOF
echo "node mode: ${PATRIK_NODE_MODE}"
exec /opt/patrik/patrik-node-agent
