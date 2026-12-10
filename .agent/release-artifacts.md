# Release artefacts — 0.1.0 (pre-release, unsigned, not published)

Built on 2026-12-10 on the development machine (Windows 11). Build outputs are gitignored; this file records what was produced.

| Artefact | Path | Size | SHA-256 |
| --- | --- | --- | --- |
| Android (debug, all ABIs) | `apps/android/app/build/outputs/apk/debug/app-debug.apk` | 51.5 MB | `25fd76be8c15c3dfcaf3b403ef040657b83710c1692eb7b431ebd54084af0bb2` |
| Android (release, unsigned, R8) | `apps/android/app/build/outputs/apk/release/app-release-unsigned.apk` | 17.2 MB | `5df6776e0e5c32b232043d8e81274b14702b19ce97bc92d2b2e1c5c7e0f7e00c` |
| Android App Bundle (release, unsigned) | `apps/android/app/build/outputs/bundle/release/app-release.aab` | 10.4 MB | `bdf3005ab7a508ce0dfdd6a67c915bad3c6548c589f3211ee3485f16e5487dfd` |
| Windows installer (NSIS, unsigned) | `apps/desktop/src-tauri/target/release/bundle/nsis/PATRIK VPN_0.1.0_x64-setup.exe` | 5.1 MB | `7b1caf4d0a3bddba1d14b67e1db9d45bd083c774476d34c7a1cb6fb90db05770` |
| Windows installer (MSI, unsigned) | `apps/desktop/src-tauri/target/release/bundle/msi/PATRIK VPN_0.1.0_x64_en-US.msi` | 6.7 MB | `d85ffc3425e003aa54e21db20f059b038b55499dbcb869b8bc62dc5282c05da8` |

Not produced here: macOS DMG, Linux AppImage/DEB (need macOS/Linux CI runners), signed builds (no signing credentials).


## Session 2 builds (2026-12-10) — verification builds, version 0.1.0, unsigned, not release candidates

| Artefact | Path | Size | SHA-256 | Built |
| --- | --- | --- | --- | --- |
| Windows installer (NSIS, unsigned; hooks stop/install the service idempotently) | `apps/desktop/src-tauri/target/release/bundle/nsis/PATRIK VPN_0.1.0_x64-setup.exe` | 5.48 MiB | `7caf1ffeefbf5561eef22baf77833409a3b82a21d22884609ea2a7aacc5c8470` | 06:53Z |
| Windows installer (MSI, unsigned; WiX ServiceInstall/ServiceControl, tables verified) | `apps/desktop/src-tauri/target/release/bundle/msi/PATRIK VPN_0.1.0_x64_en-US.msi` | 7.22 MiB | `3e0a42a60720ba67bca33e27f5186a5d7932bd58272259b69a729cc4ae91c5a2` | 07:06Z |
| Android debug APK for the emulator lab (API `http://10.0.2.2:18480`) — lab build only | `apps/android/app/build/outputs/apk/debug/app-debug.apk` | 49.6 MiB | `026c9004bcfb021ed403642d889ccfe167568865b6ec9115c829f218beec5139` | 08:35Z |

The installers predate later session-2 fixes in shared networking code (DNS upstream validation,
OpenVPN sanitiser) and were built for verification of the service integration; the Android
release APK/AAB from session 1 predate the `ApiClient` crash fix. Rebuild all release artefacts
with a version bump before any distribution (docs/RELEASING.md). Nothing is signed.

## Session 5 builds (2026-12-10, ~11:30Z) — own-server MVP, version 0.1.0, unsigned, not release candidates

Built with `VITE_API_BASE_URL=https://api.patrikvpn.example` (placeholder: account mode needs a deployed API;
own-server mode does not). Daemon `patrik-daemon.exe` SHA-256 `280800f31466659461114a3eba593256fee88a2358292fd05d99959d7123ffb4`
(11,795,968 bytes; size confirmed in the MSI File table). `scripts/inspect-msi.ps1 -Require` PASS.

| Artefact | Path | Size | SHA-256 |
| --- | --- | --- | --- |
| Windows installer (NSIS, unsigned) | `apps/desktop/src-tauri/target/release/bundle/nsis/PATRIK VPN_0.1.0_x64-setup.exe` | 5.50 MiB | `bc3a6cf1fd2f2f3c8e21652b422c8c170d8a3d03bd893d648d113ea07ef6379f` |
| Windows installer (MSI, unsigned) | `apps/desktop/src-tauri/target/release/bundle/msi/PATRIK VPN_0.1.0_x64_en-US.msi` | 7.25 MiB | `ff7b4c258ce542a3ef9491c43edfda01ccfd251c815eea6da7d02787c9e24e74` |
