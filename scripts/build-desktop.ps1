# Builds the Windows desktop installers:
#  1. patrik-daemon.exe (Go) -> apps/desktop/src-tauri/binaries/
#  2. wintun.dll (official signed binary, path given by -WintunDll)
#  3. Tauri bundles with VITE_API_BASE_URL baked into the UI:
#     - NSIS: daemon shipped as a resource, service registered by windows/hooks.nsh
#     - MSI:  daemon installed by the WiX component in windows/service.wxs
#             (ServiceInstall/ServiceControl), merged in via tauri.msi.conf.json
# In-app updates are compiled in only when PATRIK_UPDATER_PUBKEY and
# PATRIK_UPDATER_ENDPOINT are set (see docs/RELEASING.md); updater artefacts are
# signed only when TAURI_SIGNING_PRIVATE_KEY is set.
param(
    [string]$ApiBaseUrl = "https://api.patrikvpn.example",
    [Parameter(Mandatory = $true)][string]$WintunDll,
    [string]$Version = "0.1.0"
)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot "devenv.ps1")
$desktop = Join-Path $root "apps/desktop"
$packageVersion = (Get-Content -Raw (Join-Path $desktop "src-tauri/tauri.conf.json") | ConvertFrom-Json).version
if ($Version -cne $packageVersion) { throw "Daemon version must match Tauri version ($packageVersion)" }
$extra = @()
if ($env:TAURI_SIGNING_PRIVATE_KEY) {
    node (Join-Path $PSScriptRoot "write-updater-config.mjs")
    if ($LASTEXITCODE -ne 0) { throw "Invalid updater build settings" }
    $extra = @("--config", "src-tauri/target/patrik-updater.conf.json")
}
$bin = Join-Path $root "apps/desktop/src-tauri/binaries"
New-Item -ItemType Directory -Force -Path $bin | Out-Null

Push-Location $root
go build -trimpath -ldflags "-s -w -X github.com/patrikvpn/patrik-vpn/networking/daemon.Version=$Version" -o (Join-Path $bin "patrik-daemon.exe") ./networking/cmd/patrik-daemon
if ($LASTEXITCODE -ne 0) { throw "daemon build failed" }
$wintunTarget = Join-Path $bin "wintun.dll"
if ((Resolve-Path $WintunDll).Path -ne [System.IO.Path]::GetFullPath($wintunTarget)) {
    Copy-Item $WintunDll $wintunTarget -Force
}
$sig = Get-AuthenticodeSignature $wintunTarget
if ($sig.Status -ne "Valid" -or $sig.SignerCertificate.Subject -notmatch "WireGuard") {
    throw "wintun.dll must be the official signed WireGuard LLC binary (signature: $($sig.Status))"
}
Pop-Location

$env:VITE_API_BASE_URL = $ApiBaseUrl
Push-Location $desktop
pnpm tauri build --bundles nsis @extra
if ($LASTEXITCODE -ne 0) { Pop-Location; throw "NSIS build failed" }
pnpm tauri build --bundles msi --config src-tauri/tauri.msi.conf.json @extra
if ($LASTEXITCODE -ne 0) { Pop-Location; throw "MSI build failed" }
if ($env:TAURI_SIGNING_PRIVATE_KEY) {
    cargo run --locked --manifest-path src-tauri/Cargo.toml --example verify_update_bundles -- src-tauri/target/release/bundle
    if ($LASTEXITCODE -ne 0) { Pop-Location; throw "Signed update bundle verification failed" }
}
Pop-Location
Get-ChildItem (Join-Path $root "apps/desktop/src-tauri/target/release/bundle") -Recurse -Include *.exe, *.msi |
    ForEach-Object { "{0}  {1}" -f (Get-FileHash $_.FullName -Algorithm SHA256).Hash, $_.FullName }
