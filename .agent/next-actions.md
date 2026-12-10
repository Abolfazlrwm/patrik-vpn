# Next Actions (in order) — after session 2 (2026-12-10)

1. **User:** run the Windows elevated verification and send back the log:
   `powershell -NoProfile -ExecutionPolicy Bypass -File "D:\new Github\patrik vpn\scripts\verify-windows-elevated.ps1"`
   from an elevated PowerShell (Docker Desktop running). Fix whatever it finds (crash-window numbers,
   WFP filter cleanup, DNS restore).
2. **User:** move Docker Desktop's disk image to D: (Settings → Resources → Advanced → Disk image
   location) so Docker work can run in FULL mode (admin image build, monitoring profile).
3. Android: extend `TestAndroidEmulator` (failover, airplane mode, process death, permission
   revocation, reboot restore, expired subscription); add a CI emulator job (reactivecircus/android-emulator-runner).
4. Release: create updater/signing keys (docs/RELEASING.md); make release signing record the version
   in the trusted comment; bump to 0.2.0 across Go/TS/Tauri/Android; rebuild + checksum; tag.
5. gosec: triage the CI SARIF report, then make the job blocking.
6. Wire OpenVPN into the daemon API/UI if still required; persistent WFP filters for crash safety.
7. Playwright + axe accessibility tests (P6, not done in session 2).
