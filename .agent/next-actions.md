# Next actions — session 5 handoff (2026-12-10T12:06Z)

1. **User action that unblocks the next verification:** install `PATRIK VPN_0.1.0_x64-setup.exe` on this PC, import the `.conf` of a real WireGuard server (wg-easy/VPS) and connect; or run `scripts/verify-windows-elevated.ps1` in an elevated PowerShell. Either produces the first evidence for the system-wide Windows tunnel.
2. Next engineering phase: follow `docs/prompts/phase-2-professional.fa.md` (one-command server install script, Android .conf/QR import, desktop polish, signed 0.2.0 release chain).
3. Backend regression: start `patrik-test-pg`/`patrik-test-redis` and run `$env:PATRIK_REQUIRE_INTEGRATION="1"; go test ./... -count=1` (not run in session 5; backend unchanged).
4. Older backlog: see git history of this file (Android emulator extensions, gosec triage, Playwright/axe, persistent WFP filters).
