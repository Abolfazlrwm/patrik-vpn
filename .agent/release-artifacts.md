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
