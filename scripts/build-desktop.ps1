# Builds the Windows desktop installer:
#  1. patrik-daemon.exe (Go) -> apps/desktop/src-tauri/binaries/
#  2. wintun.dll (official signed binary, path given by -WintunDll)
#  3. Tauri bundle (NSIS + MSI) with VITE_API_BASE_URL baked into the UI
param(
    [string]$ApiBaseUrl = "https://api.patrikvpn.example",
    [Parameter(Mandatory = $true)][string]$WintunDll,
    [string]$Version = "0.1.0"
)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot "devenv.ps1")
$bin = Join-Path $root "apps/desktop/src-tauri/binaries"
New-Item -ItemType Directory -Force -Path $bin | Out-Null

Push-Location $root
go build -trimpath -ldflags "-s -w -X github.com/patrikvpn/patrik-vpn/networking/daemon.Version=$Version" -o (Join-Path $bin "patrik-daemon.exe") ./networking/cmd/patrik-daemon
Copy-Item $WintunDll (Join-Path $bin "wintun.dll") -Force
Pop-Location

$env:VITE_API_BASE_URL = $ApiBaseUrl
Push-Location (Join-Path $root "apps/desktop")
pnpm tauri build --bundles nsis,msi
Pop-Location
Get-ChildItem (Join-Path $root "apps/desktop/src-tauri/target/release/bundle") -Recurse -Include *.exe, *.msi |
    ForEach-Object { "{0}  {1}" -f (Get-FileHash $_.FullName -Algorithm SHA256).Hash, $_.FullName }
