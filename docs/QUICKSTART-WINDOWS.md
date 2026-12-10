# PATRIK VPN on Windows — quick start (MVP, own-server mode)

This is the first usable desktop product: install the app on a Windows 10/11 PC, import the
WireGuard configuration of **a server you control**, connect. No PATRIK account or PATRIK backend is
needed for this mode.

> Status: 0.1.0 test build, **unsigned** (Windows SmartScreen will warn), not a release candidate.
> The account mode (sign in, server list issued by the PATRIK API) needs a deployed backend; see
> [DEPLOYMENT.md](../DEPLOYMENT.md).

## 1. You need a WireGuard server

Any standard WireGuard server works, for example:

- a VPS with [wg-easy](https://github.com/wg-easy/wg-easy) (web UI that exports client `.conf` files),
- PiVPN, a router with WireGuard (OpenWrt, MikroTik, FRITZ!Box …), or a hand-made `wg-quick` server.

Create a client on the server and download its `.conf` file. A typical file:

```ini
[Interface]
PrivateKey = <client private key>
Address = 10.8.0.2/24
DNS = 1.1.1.1

[Peer]
PublicKey = <server public key>
PresharedKey = <optional>
Endpoint = vpn.example.com:51820
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
```

Supported: one `[Peer]`, IPv4/IPv6 addresses, DNS servers, MTU, PresharedKey, host-name or IP
endpoints, `PersistentKeepalive`. `PreUp/PostUp/PreDown/PostDown`, `Table`, `ListenPort`,
`FwMark`, `SaveConfig` and DNS search domains are **ignored** (scripts are never executed) and shown
as "ignored" in the app.

## 2. Install

Run `PATRIK VPN_0.1.0_x64-setup.exe` (or the `.msi`). Windows asks for administrator approval once:
the installer registers the **PatrikVPN** background service, which owns the tunnel (Wintun adapter,
routes, DNS, firewall). The app itself runs without administrator rights.

Because the build is unsigned, SmartScreen shows "Windows protected your PC" → *More info* → *Run
anyway*. Only do this for an installer you built yourself or received from a trusted source.

## 3. Connect

1. Start **PATRIK VPN** → on the sign-in screen choose **Use my own WireGuard server**.
2. **My servers** → *Choose .conf file* (or paste the text) → *Import configuration*.
   The keys go to the service once, are stored encrypted (DPAPI, service-only file ACL) and are never
   shown again.
3. **Home** → **Connect**. The state turns *Connected* only after a real WireGuard handshake with your
   server. Throughput, session time and handshake age are read from the WireGuard device.
4. Optional (Settings): kill switch, strict DNS, IPv6 leak blocking, allow LAN, split tunnelling by
   network (CIDR), auto-connect, launch at startup, language (English/فارسی), theme.

If the configuration has no `DNS =` line the app warns you: your normal DNS resolver keeps being used.

## 4. Troubleshooting

| Symptom | Cause / fix |
| --- | --- |
| "The PATRIK VPN service is not running" | Reinstall, or in an administrator PowerShell: `sc.exe start PatrikVPN` |
| `handshake_timeout` | Server unreachable on its UDP port, wrong keys/PresharedKey, or the client was removed on the server |
| `endpoint_unresolved` | The endpoint host name cannot be resolved and no earlier address is known |
| Connected but no internet | Server lacks NAT/forwarding, or `AllowedIPs` does not include `0.0.0.0/0` |

Diagnostics (tab *Diagnostics*) shows adapter, DNS and handshake checks.

## Verified vs. not yet verified

- Verified automatically (CI-style tests on the build machine): `.conf` parsing incl. fuzzing; import →
  connect with a **real WireGuard handshake including PresharedKey** against a userspace WireGuard
  server; wrong PresharedKey never reports Connected; keys never returned by the API and not stored in
  plaintext on Windows; cached endpoint address when DNS is unavailable.
- Not yet verified on this Windows machine with administrator rights: the installed service bringing up
  the system-wide Wintun tunnel, WFP kill switch and DNS settings (operator-run
  `scripts/verify-windows-elevated.ps1`; see TASKS.md).
