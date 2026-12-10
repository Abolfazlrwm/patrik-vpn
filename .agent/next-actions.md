# Next actions — session 3 handoff (2026-12-10)

1. **Blocking user action: free space on C:.** Last measured ~2 GiB. Do not run the elevated Windows script, Cargo, Docker, a browser or the emulator now. Exceeding 5 GiB alone is not build approval.
2. For the next engineering session: measure C:/D: first, confirm job-specific headroom and D: caches/TEMP, then from the repository root dot-source `scripts/devenv.ps1`. With pinned workspace dependencies present, run `cargo test --offline --locked --manifest-path apps/desktop/src-tauri/Cargo.toml --lib updater::tests::` with a fresh log on D:. No production keys are needed. Verify the valid CLI fixture, changed bytes, foreign key, mismatch, missing signed/manifest version and edited trusted comment. Do not claim success from source inspection.
3. Only with confirmed space for a controlled bundle run: use a clean workspace/output and a **disposable** signing pair and HTTPS endpoint setting. Build signed test bundles using the existing platform packaging paths; retain verifier stdout, artefact hashes and provenance. Fail the run on missing `.sig`, wrong key, version mismatch or unverifiable payload. No install, publish or version change is needed for this gate. A later Windows host lab remains separate and operator-run.

## Older session-2 backlog (not instructions to execute now)
3. Android: extend `TestAndroidEmulator` (failover, airplane mode, process death, permission
   revocation, reboot restore, expired subscription); add a CI emulator job (reactivecircus/android-emulator-runner).
4. Eventual release: after acceptance and separate authorization, obtain release credentials and rebuild on trusted platform runners. Current test installers remain unsigned and unpublished.
5. gosec: triage the CI SARIF report, then make the job blocking.
6. Wire OpenVPN into the daemon API/UI if still required; persistent WFP filters for crash safety.
7. Playwright + axe accessibility tests (P6, not done in session 2).
