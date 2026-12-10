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
signature from another key, a replayed older release announced as newer, or a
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

`latest.json` is an offer, not a signed manifest. Require an explicit semver `version`; notes and dates are **not** authenticated by the artefact signature. Immediately before installation, the plugin verifies the bytes with the embedded key, verifies the global signature over the trusted comment, and compares its `version:` field with the offer. There is no switch for accepting unversioned signatures.

Use the lockfile-pinned Tauri CLI (2.13.0). Its bundled changelog documents two different signing paths: `tauri build` with `createUpdaterArtifacts` signs with the configured app version; standalone `tauri signer sign` needs `--app-version`. The unversioned signature observed in session 2 used the latter **without** that flag. Never work around it on the client. For a genuine build whose provenance and version are known, the manual equivalent from `apps/desktop` is:

```powershell
$version = (Get-Content -Raw src-tauri/tauri.conf.json | ConvertFrom-Json).version
pnpm tauri signer sign --app-version $version $artifactPath
```

The local packaging script and CI request updater artefacts only when signing is configured. They give the bundler the public key and HTTPS endpoint and then check each expected payload and `.sig` with `verify_update_bundles` **before** reporting success or uploading. This offline gate reads the version from `tauri.conf.json`, not from a filename or the signature. It uses the actual plugin's `restore_update` and `Update::verify`; it does not fetch or install. Use a clean bundle directory. On macOS the updater payload is the `.app.tar.gz`, not the `.dmg`. Use the exact verified payload and the trimmed `.sig` contents in the manifest. Never re-label stale installers as new versions.

**Verification boundary (session 3):** source traced, changes and acceptance tests written; not run on the disk-constrained host. The prior five client tests are not proof that the bundler produced usable signed installers. The unsigned 0.1.0 test installers are **not** release candidates. After the disk safety check, the focused regression command (from repo root, with the workspace CLI already installed) is:

```powershell
. .\scripts\devenv.ps1
cargo test --offline --locked --manifest-path apps/desktop/src-tauri/Cargo.toml --lib updater::tests::
```

This exercises a CLI-signed test payload with an ephemeral key and tests rejection; it is not a full installer build. Verify the real bundler separately in a controlled build using a disposable key. Do not publish the fixture, and do not use production credentials for acceptance testing.

## Checksums and versions

- `SHA256SUMS` for every artefact (CI job `checksums`; locally `Get-FileHash -Algorithm SHA256`).
- Keep the version identical in `apps/desktop/src-tauri/tauri.conf.json`, `Cargo.toml`,
  the `package.json` files, `apps/android/app/build.gradle.kts` (`versionName`, increase
  `versionCode`), the daemon (`-X …/networking/daemon.Version=`) and `CHANGELOG.md`.
- Authenticode signing of the Windows installers needs a code-signing certificate (not available
  here); see DEPLOYMENT.md §7.
