# Next Actions (in order)

1. With the user: move Docker Desktop's disk image to D: (Settings → Resources → Advanced) or free C:.
2. Windows real-host test (elevated): `patrik-daemon install`, desktop app connect/disconnect, WFP kill
   switch during node outage, DNS/IPv6 leak checks (e.g. resolve via tunnel only, `curl -6` blocked).
3. Android emulator test against a local API + userspace node agent (emulator → host 10.0.2.2):
   consent flow, CONNECTED gate (handshake + DNS), failover, lockdown status, reboot restore.
4. Linux/macOS privileged CI jobs for platform layers (nftables/pf rules applied, leak tests).
5. MSI service registration (WiX custom action) and Tauri updater with signature verification once a
   signing key exists.
6. Redis pub/sub fan-out for node peer notifications across API replicas.
7. Staging: Terraform + Ansible, SMTP, Stripe test mode, backup/restore drill.
