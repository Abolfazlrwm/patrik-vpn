# Releasing the desktop app

## Installers

```powershell
. .\scripts\devenv.ps1
.\scripts\build-desktop.ps1 -WintunDll <path to the official signed wintun.dll> -ApiBaseUrl https://api.<your-domain>
```

- **NSIS** (`…\bundle\nsis\PATRIK VPN_<v>_x64-setup.exe`): ships `patrik-daemon.exe` as a resource;
  `windows/hooks.nsh` stops a running service before files are replaced and runs the idempotent
  `patrik-daemon install` afterwards (creates or re-points and restarts the `PatrikVPN` service).
- **MSI** (`…\bundle\msi\PATRIK VPN_<v>_x64_en-US.msi`): built with
  `--config src-tauri/tauri.msi.conf.json`; the WiX component in `windows/service.wxs` installs the
  daemon exactly once with native `ServiceInstall`/`ServiceControl`/`MsiServiceConfig` rows
  (auto start, LocalSystem, unrestricted service SID; started on install, stopped on
  upgrade/uninstall, removed on uninstall). Restart-on-failure is applied by the service itself at
  start (WiX 3 writes failure-action rows that fail ICE102).
- Check an MSI without installing it: `.\scripts\inspect-msi.ps1 -Msi <file> -Require` (CI runs it).
- Real installation, service start/stop, kill switch and uninstall on Windows are covered by
  `scripts/verify-windows-elevated.ps1`, which a person runs from an elevated PowerShell.

## Signed in-app updates

The desktop app uses `tauri-plugin-updater`. Updates are compiled in only when the build has both
`PATRIK_UPDATER_PUBKEY` and `PATRIK_UPDATER_ENDPOINT`; otherwise Settings → Updates says that
automatic updates are disabled. The plugin verifies the minisign signature of the downloaded
artefact with the embedded public key before anything is installed; a modified artefact, a
signature from another key, a replayed older release announced as newer, or (by default) a
signature without a signed version are rejected — see the tests in
`apps/desktop/src-tauri/src/updater.rs` (`cargo test`, run with throwaway keys).

### Create the production key (once, on a trusted machine, outside the repository)

```powershell
cd "D:\new Github\patrik vpn\apps\desktop"
pnpm tauri signer generate -w "$env:USERPROFILE\.patrik-release\patrik-updater.key"
# choose a strong password when prompted; the command prints the PUBLIC key
```

- Back up `patrik-updater.key` and its password offline (losing them means existing installations
  can never be updated again).
- CI secrets: `TAURI_SIGNING_PRIVATE_KEY` = contents of `patrik-updater.key`,
  `TAURI_SIGNING_PRIVATE_KEY_PASSWORD` = the password.
- CI variables: `PATRIK_UPDATER_PUBKEY` = contents of `patrik-updater.key.pub`,
  `PATRIK_UPDATER_ENDPOINT` = `https://updates.<your-domain>/desktop/latest.json`.
- With the secret set, the build creates `.sig` files next to the installers
  (`createUpdaterArtifacts`). Publish a `latest.json` such as:

```json
{
  "version": "0.2.0",
  "notes": "…",
  "pub_date": "2026-12-10T12:00:00Z",
  "platforms": {
    "windows-x86_64": { "signature": "<contents of the .sig file>", "url": "https://updates.<your-domain>/desktop/PATRIK VPN_0.2.0_x64-setup.exe" }
  }
}
```

### Signed version (downgrade protection)

The app is built with `requireSignedVersion`: the signature's trusted comment must carry
`version:<x.y.z>` equal to the manifest's version, so a tampered manifest cannot pair a new version
number with an older, validly signed installer. **Verified limitation:** `tauri signer sign` from
Tauri CLI 2.13.0 writes only `timestamp:` and `file:` into the trusted comment (checked with a
throwaway key on 2026-12-10). Until the release pipeline signs with a versioned trusted comment
(minisign `-t "timestamp:…\tfile:…\tversion:0.2.0"` with the same key), either sign that way or
build with `PATRIK_UPDATER_REQUIRE_SIGNED_VERSION=false`, accepting that the only remaining
downgrade guard is TLS on the update host plus the "only newer versions" comparator.

## Checksums and versions

- `SHA256SUMS` for every artefact (CI job `checksums`; locally `Get-FileHash -Algorithm SHA256`).
- Keep the version identical in `apps/desktop/src-tauri/tauri.conf.json`, `Cargo.toml`,
  the `package.json` files, `apps/android/app/build.gradle.kts` (`versionName`, increase
  `versionCode`), the daemon (`-X …/networking/daemon.Version=`) and `CHANGELOG.md`.
- Authenticode signing of the Windows installers needs a code-signing certificate (not available
  here); see DEPLOYMENT.md §7.
