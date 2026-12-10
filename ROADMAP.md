# Roadmap

Priorities after 0.1.0, ordered by risk reduction. Items move to TASKS.md when work starts.

## Before a public beta (blocking)
1. **Real-host verification** of Windows (WFP kill switch, Wintun, DNS), Linux (nftables, policy
   routing) and macOS (pf, utun) with elevated privileges, including DNS/IPv6 leak tests and kill-switch
   tests during tunnel failure and daemon crash.
2. **Android device/emulator testing:** VPN consent, connect/disconnect, Always-on + lockdown,
   network hand-over (Wi-Fi ↔ cellular), airplane mode, reboot restore, permission revocation, Doze.
3. **Code signing and notarisation** (Authenticode, Apple Developer ID, Play upload key) and **signed
   update verification** (Tauri updater with an Ed25519 public key; checksums on the download page).
4. **Staging deployment** with real domains, TLS, SMTP, Stripe test mode and two or more VPN nodes
   provisioned by Terraform + Ansible; restore drill from backup.
5. **Independent security review / penetration test** of the API, clients and node configuration.

## Product
- Android: VLESS/REALITY transport (Xray-core via a mobile library) and multi-hop.
- Desktop: per-app split tunnelling (Windows WFP callout driver, Linux cgroup-based routing, macOS
  Network Extension), MSI service registration, Windows kill switch compatible with LAN access.
- iOS client (Network Extension + WireGuardKit).
- Server-side: WireGuard pre-shared keys per peer, PQ-hybrid key exchange when available upstream,
  per-region status page with history, admin 2-person approval for role grants.
- Web: account security keys (WebAuthn), localised legal pages reviewed by counsel.

## Operations
- Multi-replica peer-change fan-out via Redis pub/sub (today: in-process broker + poll timeout).
- Automated node health probing from multiple vantage points; capacity-based admission control.
- SBOM generation and signed container images (cosign) in CI.
