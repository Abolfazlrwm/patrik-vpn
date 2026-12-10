#Requires -RunAsAdministrator
# Windows platform verification with real administrator rights (run by a
# person, from an elevated PowerShell; it is never run automatically):
#
#   cd "D:\new Github\patrik vpn"
#   powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify-windows-elevated.ps1
#
# What it does (tests/linuxlab/windows_host_test.go, TestWindowsHost):
#   * starts the Linux lab on Docker Desktop: PostgreSQL, Redis, the API and two
#     kernel-WireGuard nodes whose UDP ports are published on 127.0.0.1;
#   * builds patrik-daemon.exe from this tree, installs it as the PatrikVPN
#     service (patrik-daemon install), registers a lab account and device;
#   * connects with kill switch + strict DNS + IPv6 blocking and checks: handshake
#     before "connected", WFP block filters, routes, DNS answered by the tunnel
#     resolver, external resolvers and IPv6 blocked;
#   * stops node 1: kill-switch filters must hold, nothing may reach the internet
#     while down, fail-over to node 2;
#   * kills the daemon process: measures the fail-open window until the service
#     restarts and re-applies the filters, then expects a reconnect;
#   * disconnects: no WFP filters, no adapter, routes and DNS restored;
#   * uninstalls the service. Cleanup also runs when a step fails.
#
# Requirements: Docker Desktop running (Linux containers), Go, no existing
# PatrikVPN service, no active WireGuard-for-Windows tunnel, wintun.dll in
# apps\desktop\src-tauri\binaries (official signed build).
# Output: .cache\logs\windows-elevated-<UTC>.txt and evidence under
# .cache\linuxlab\<UTC>\ (windows-*.txt). Send both back for review.
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
. (Join-Path $PSScriptRoot "devenv.ps1")

$freeC = [math]::Round((Get-PSDrive C).Free / 1GB, 1)
if ($freeC -lt 5) { throw "C: has only $freeC GB free; free space (or move Docker's disk image to D:) before running" }
docker info --format "{{.OSType}}" | Out-Null
if ($LASTEXITCODE -ne 0) { throw "Docker Desktop is not running" }
$dll = Join-Path $root "apps\desktop\src-tauri\binaries\wintun.dll"
$sig = Get-AuthenticodeSignature $dll
if ($sig.Status -ne "Valid" -or $sig.SignerCertificate.Subject -notmatch "WireGuard") {
    throw "wintun.dll must be the official signed WireGuard LLC build (signature: $($sig.Status))"
}
if (Get-Service -Name PatrikVPN -ErrorAction SilentlyContinue) {
    throw "A PatrikVPN service already exists. Uninstall PATRIK VPN first; this script must not touch a real installation."
}

$stamp = (Get-Date).ToUniversalTime().ToString("yyyyMMddTHHmmssZ")
$logDir = Join-Path $root ".cache\logs"
New-Item -ItemType Directory -Force -Path $logDir | Out-Null
$log = Join-Path $logDir "windows-elevated-$stamp.txt"
"PATRIK VPN Windows elevated verification, started $stamp (UTC)" | Out-File -FilePath $log -Encoding utf8
"Windows: $((Get-CimInstance Win32_OperatingSystem).Caption) $((Get-CimInstance Win32_OperatingSystem).Version)" | Out-File -FilePath $log -Append -Encoding utf8

go test -tags "linuxlab windowslab" -count=1 -timeout 30m -run TestWindowsHost -v ./tests/linuxlab 2>&1 |
    ForEach-Object { $line = "$_"; $line | Out-File -FilePath $log -Append -Encoding utf8; $line }
$code = $LASTEXITCODE

if (Get-Service -Name PatrikVPN -ErrorAction SilentlyContinue) {
    Write-Warning "The PatrikVPN service is still registered; removing it."
    & (Join-Path $root ".cache\winlab\bin\patrik-daemon.exe") uninstall
}
""
if ($code -eq 0) { "RESULT: PASS" } else { "RESULT: FAIL (exit $code)" }
"Log: $log"
