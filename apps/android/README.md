# PATRIK VPN for Android

Kotlin + Jetpack Compose (Material 3) client built on the official WireGuard Android library
(`com.wireguard.android:tunnel`, wireguard-go via `GoBackend` and `VpnService`). Minimum Android 9
(API 28), target API 36, compiled against API 37.1.

## Architecture

| Package | Responsibility |
| --- | --- |
| `data` | `ApiClient` (OkHttp, single-flight token refresh), `SecureStore` (Android Keystore AES-GCM), `SettingsStore`, `SessionRepository` (sign-in, device registration/repair, key rotation), `ServerRepository` (catalogue, TCP latency, server-side ranking) |
| `vpn` | `TunnelController` (connection engine), `TunnelPlanner` + `Cidr` (routes identical to the Go engine), `DnsProbe` (in-tunnel health check), `NetworkMonitor`, `TunnelService` (foreground service + notification), `QuickTileService`, `BootReceiver` |
| `ui` | Compose screens: sign-in/registration (MFA), home (connect button, live stats), servers (search, favourites, recents, latency), settings (privacy modes, split tunnelling, kill-switch status, language, theme), account (plan, usage, devices, key rotation), diagnostics |

Connection flow: ensure device registration → measure TCP latency → ask the API to rank servers →
request configurations for up to three candidates (cached, sealed) → bring the tunnel up →
**Connected only after a WireGuard handshake and an answer from the node's in-tunnel resolver** →
supervise (handshake age, idle-time DNS probes, network hand-over) → fail over through the cached
candidates → bounded reconnection backoff. If the VPN permission is revoked or another VPN app
takes over, the app stops and says so instead of fighting for the tunnel.

## Platform behaviour and limitations

- **Kill switch:** Android only allows the system to block traffic outside the VPN. Enable
  *Settings → Network → VPN → PATRIK VPN → Always-on VPN* and *Block connections without VPN*. The
  app shows whether lockdown is active (`GoBackend.isLockdownEnabled`). Without it, traffic can leave
  unprotected for a moment while switching servers.
- **Always-on start / reboot:** restored with the cached plan (works under lockdown, where the API
  is unreachable until the tunnel is up). "Connect on start-up" handles reboots without Always-on.
- **Split tunnelling:** per-app include or exclude (Android allows one mode at a time). The app
  itself always stays inside the tunnel so its API calls and health probes are protected.
- **DNS:** all DNS from tunnelled apps goes to the tunnel resolver. With *Private DNS* set to a
  specific provider, Android sends DNS-over-TLS to that provider (still inside the tunnel).
- **Protocols:** WireGuard over UDP only. VLESS-obfuscated transports and multi-hop are desktop-only
  in this release.
- **Background:** a `specialUse` foreground service supervises the connection while the UI is closed;
  monitoring slows to 5 s intervals when the screen is off.

## Build

```powershell
. ..\..\scripts\devenv.ps1; . ..\..\scripts\android-env.ps1   # repository-local JDK/SDK on Windows
./gradlew testDebugUnitTest lintDebug                              # JVM unit tests + Android Lint
./gradlew assembleDebug -Ppatrik.apiBaseUrl=http://10.0.2.2:8080   # emulator → host API (debug allows cleartext to 10.0.2.2)
./gradlew assembleRelease bundleRelease -Ppatrik.apiBaseUrl=https://api.example.com -Ppatrik.webBaseUrl=https://www.example.com
```

Outputs: `app/build/outputs/apk/debug/app-debug.apk`, `app/build/outputs/apk/release/app-release-unsigned.apk`
(or `app-release.apk` when signed), `app/build/outputs/bundle/release/app-release.aab`.

### Release signing

Create `apps/android/keystore.properties` (gitignored, never commit):

```
storeFile=/secure/path/upload-keystore.jks
storePassword=...
keyAlias=upload
keyPassword=...
```

Release builds are signed automatically when the file exists. Use Play App Signing with a separate
upload key. Release builds use R8 (minify + resource shrinking), TLS-only networking (system CAs
only), no backups (`allowBackup=false`, data-extraction rules exclude everything).

### Dependencies

Versions live in `gradle/libs.versions.toml`; resolution is locked in `app/gradle.lockfile`
(update with `./gradlew :app:dependencies --write-locks`) and the Gradle distribution is pinned by
SHA-256 in `gradle/wrapper/gradle-wrapper.properties`.

## Store listing

Play Store metadata (English and Persian) is in `fastlane/metadata/android/` in the layout used by
`fastlane supply`. The app has **not** been published.

## Verification status

JVM unit tests (routes, CIDR math, DNS probe against a local resolver, API client refresh/error
handling) pass; debug/release APKs and the AAB build; Lint is clean apart from the target-API notice.
The app has not yet been run on a device or emulator in this environment — see `TASKS.md`.
